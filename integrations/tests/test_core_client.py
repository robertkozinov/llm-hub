import httpx
import pytest

from llmhub_integrations.core_client import CoreClient, CoreError, ServerStatus
from llmhub_integrations.models import CatalogEntry, ModelStatus, ToolInfo
from tests.fakes.fake_core import FakeCore
from tests.fakes.mock_http import MockHttpFactory

DOWNLOADING = ModelStatus(
    hf_repo="bartowski/Llama-3.2-3B-Instruct-GGUF",
    quantization="Q4_K_M",
    ollama_name="hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
    status="downloading",
    progress=0.42,
    size_bytes=2019373888,
)


async def test_put_catalog(core_client: CoreClient, fake_core: FakeCore) -> None:
    entry = CatalogEntry(
        registry_name="io.github.github/github-mcp-server",
        version="0.5.0",
        description="GitHub API",
        package_type="npm",
        is_recommended=True,
        run_config={"transport": "stdio", "command_or_url": "npx -y @github/mcp-server@0.5.0"},
    )

    await core_client.put_catalog([entry])

    assert fake_core.calls == [
        (
            "PUT",
            "/internal/mcp/catalog",
            {
                "entries": [
                    {
                        "registry_name": "io.github.github/github-mcp-server",
                        "version": "0.5.0",
                        "description": "GitHub API",
                        "package_type": "npm",
                        "is_recommended": True,
                        "run_config": {
                            "transport": "stdio",
                            "command_or_url": "npx -y @github/mcp-server@0.5.0",
                        },
                    }
                ]
            },
        )
    ]


async def test_put_tools(core_client: CoreClient, fake_core: FakeCore) -> None:
    tools = [
        ToolInfo(name="echo", description="Echo text", input_schema={"type": "object"}),
        ToolInfo(name="extra", input_schema=None),
    ]

    await core_client.put_tools("my-server", tools)

    assert fake_core.calls == [
        (
            "PUT",
            "/internal/mcp/servers/my-server/tools",
            {
                "tools": [
                    {
                        "name": "echo",
                        "description": "Echo text",
                        "input_schema": {"type": "object"},
                    },
                    {"name": "extra", "description": "", "input_schema": None},
                ]
            },
        )
    ]


@pytest.mark.parametrize(
    ("status", "last_error", "body"),
    [
        ("running", None, {"status": "running"}),
        (
            "error",
            "npx: command not found",
            {"status": "error", "last_error": "npx: command not found"},
        ),
    ],
)
async def test_patch_server(
    core_client: CoreClient,
    fake_core: FakeCore,
    status: ServerStatus,
    last_error: str | None,
    body: dict[str, str],
) -> None:
    await core_client.patch_server("github", status, last_error)

    assert fake_core.calls == [("PATCH", "/internal/mcp/servers/github", body)]


async def test_post_model_status(core_client: CoreClient, fake_core: FakeCore) -> None:
    accepted = await core_client.post_model_status(DOWNLOADING)

    assert accepted is True
    assert fake_core.calls == [
        (
            "POST",
            "/internal/local-models/status",
            {
                "hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF",
                "quantization": "Q4_K_M",
                "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
                "status": "downloading",
                "progress": 0.42,
                "size_bytes": 2019373888,
                "error": None,
            },
        )
    ]


async def test_post_status_of_deleted_model_is_false(
    core_client: CoreClient, fake_core: FakeCore
) -> None:
    fake_core.deleted_models.add(DOWNLOADING.ollama_name)

    assert await core_client.post_model_status(DOWNLOADING) is False


async def test_wrong_token_is_core_error(core_http: httpx.AsyncClient, fake_core: FakeCore) -> None:
    client = CoreClient(core_http, "http://core.test", "stale-token")

    with pytest.raises(CoreError) as caught:
        await client.patch_server("github", "stopped", None)

    assert (caught.value.status, caught.value.code) == (401, "invalid_api_key")
    assert fake_core.calls == []


async def test_core_down_is_core_error(mock_http: MockHttpFactory) -> None:
    def refuse(request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("connection refused", request=request)

    client = CoreClient(mock_http(refuse), "http://core.test", "token")

    with pytest.raises(CoreError) as caught:
        await client.put_tools("github", [])

    assert caught.value.status is None


async def test_report_on_deleted_server_is_core_error(
    core_client: CoreClient, fake_core: FakeCore
) -> None:
    fake_core.deleted_servers.add("github")

    with pytest.raises(CoreError) as caught:
        await core_client.patch_server("github", "error", "crashed")

    assert (caught.value.status, caught.value.code) == (404, "mcp_server_not_found")


async def test_core_failure_is_core_error(core_client: CoreClient, fake_core: FakeCore) -> None:
    fake_core.fail_with = 500

    with pytest.raises(CoreError) as caught:
        await core_client.put_catalog([])

    assert (caught.value.status, caught.value.code) == (500, "internal_error")
    assert fake_core.calls == []
    # Logged as is by every caller: the core's own text could quote what was sent.
    assert str(caught.value) == "PUT /internal/mcp/catalog: status 500, code internal_error"
