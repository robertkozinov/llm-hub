from typing import Any

import anyio
import httpx
import pytest
from fastapi import HTTPException

from llmhub_integrations.app import Deps, build_deps, create_app
from llmhub_integrations.errors import ApiError
from llmhub_integrations.models import PullRequest, ServerConfig, ToolCallRequest
from llmhub_integrations.settings import Settings
from tests.fakes.fake_services import Calls, FakeCatalog, FakeLocalModels, FakeMcp

SERVER_CONFIG = {
    "transport": "stdio",
    "command_or_url": "npx -y @github/mcp-server",
    "env": {"GITHUB_TOKEN": "ghp_secret"},
}
TOOL_CALL = {"server": "github", "tool": "create_issue", "arguments": {"title": "Tests fail"}}
PULL = {
    "hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF",
    "quantization": "Q4_K_M",
    "ollama_name": "hf.co/bartowski/Llama-3.2-3B-Instruct-GGUF:Q4_K_M",
}

# Every route of api.md section 7, as the core calls it (core/internal/integrations/client.go).
ROUTES = [
    ("GET", "/health", None),
    ("POST", "/mcp/catalog/refresh", None),
    ("POST", "/mcp/servers/github/connect", SERVER_CONFIG),
    ("POST", "/mcp/servers/github/stop", None),
    ("POST", "/mcp/tools/call", TOOL_CALL | SERVER_CONFIG),
    ("GET", "/local/search?query=llama", None),
    ("POST", "/local/models/pull", PULL),
    ("DELETE", "/local/models/hf.co%2Forg%2Frepo:Q4", None),
]


async def test_health_ok(app_client: httpx.AsyncClient) -> None:
    response = await app_client.get("/health")

    assert response.status_code == 200
    assert response.json() == {"status": "ok"}


@pytest.mark.parametrize("authorization", [None, "", "Bearer wrong-token", "Basic dGVzdA=="])
@pytest.mark.parametrize(("method", "path", "body"), [*ROUTES, ("GET", "/no/such/route", None)])
async def test_requires_token(
    app_client: httpx.AsyncClient,
    service_calls: list[tuple[Any, ...]],
    authorization: str | None,
    method: str,
    path: str,
    body: dict[str, Any] | None,
) -> None:
    del app_client.headers["Authorization"]
    headers = {} if authorization is None else {"Authorization": authorization}

    response = await app_client.request(method, path, json=body, headers=headers)

    assert response.status_code == 401
    assert response.json()["error"]["code"] == "invalid_api_key"
    assert service_calls == []


@pytest.mark.parametrize(
    ("method", "path", "body", "status", "call", "answer"),
    [
        pytest.param(
            "POST",
            "/mcp/catalog/refresh",
            None,
            202,
            ("catalog.request_refresh",),
            None,
            id="refresh",
        ),
        pytest.param(
            "POST",
            "/mcp/servers/github/connect",
            SERVER_CONFIG,
            200,
            ("mcp.connect", "github", ServerConfig.model_validate(SERVER_CONFIG)),
            {
                "tools": [
                    {
                        "name": "create_issue",
                        "description": "Create a GitHub issue",
                        "input_schema": {"type": "object"},
                    }
                ]
            },
            id="connect",
        ),
        pytest.param(
            "POST",
            "/mcp/servers/github/stop",
            None,
            204,
            ("mcp.stop", "github"),
            None,
            id="stop",
        ),
        pytest.param(
            "POST",
            "/mcp/tools/call",
            TOOL_CALL | SERVER_CONFIG,
            200,
            ("mcp.call", ToolCallRequest.model_validate(TOOL_CALL | SERVER_CONFIG)),
            {"content": [{"type": "text", "text": "Issue #12 created"}], "is_error": False},
            id="call",
        ),
        pytest.param(
            "GET",
            "/local/search?query=llama%203",
            None,
            200,
            ("local_models.search", "llama 3"),
            {
                "data": [
                    {
                        "hf_repo": "bartowski/Llama-3.2-3B-Instruct-GGUF",
                        "quantizations": ["Q4_K_M", "Q8_0"],
                        "size_bytes": 2019373888,
                        "downloads": None,
                    }
                ]
            },
            id="search",
        ),
        pytest.param(
            "POST",
            "/local/models/pull",
            PULL,
            202,
            ("local_models.start_pull", PullRequest.model_validate(PULL)),
            None,
            id="pull",
        ),
        pytest.param(
            "DELETE",
            "/local/models/hf.co%2Forg%2Frepo:Q4",
            None,
            204,
            ("local_models.delete", "hf.co/org/repo:Q4"),
            None,
            id="delete",
        ),
    ],
)
async def test_routes_call_services(
    app_client: httpx.AsyncClient,
    service_calls: list[tuple[Any, ...]],
    method: str,
    path: str,
    body: dict[str, Any] | None,
    status: int,
    call: tuple[Any, ...],
    answer: dict[str, Any] | None,
) -> None:
    response = await app_client.request(method, path, json=body)

    assert response.status_code == status
    assert service_calls == [call]
    if answer is None:
        assert response.content == b""
    else:
        assert response.json() == answer


@pytest.mark.parametrize(
    ("path", "content", "code", "param"),
    [
        pytest.param(
            "/local/models/pull",
            b'{"hf_repo": "a", "quantization": "", "ollama_name": "b", "extra": 1}',
            "invalid_json",
            None,
            id="unknown field",
        ),
        pytest.param("/local/models/pull", b"{not json", "invalid_json", None, id="not json"),
        pytest.param("/local/models/pull", b"", "invalid_json", None, id="empty body"),
        pytest.param("/local/models/pull", b"[]", "invalid_json", None, id="not an object"),
        pytest.param(
            "/local/models/pull",
            b'{"hf_repo": "a", "quantization": ""}',
            "invalid_parameter",
            "ollama_name",
            id="missing field",
        ),
        pytest.param(
            "/mcp/servers/github/connect",
            b'{"transport": "ws", "command_or_url": "x", "env": {}}',
            "invalid_parameter",
            "transport",
            id="wrong value",
        ),
        pytest.param(
            "/mcp/servers/github/connect",
            b'{"transport": "stdio", "command_or_url": "x", "env": {"TOKEN": ["s3cr3t-value"]}}',
            "invalid_parameter",
            "env",
            id="env of a wrong type",
        ),
    ],
)
async def test_invalid_body(
    app_client: httpx.AsyncClient,
    service_calls: list[tuple[Any, ...]],
    path: str,
    content: bytes,
    code: str,
    param: str | None,
) -> None:
    response = await app_client.post(
        path, content=content, headers={"Content-Type": "application/json"}
    )

    assert response.status_code == 400
    error = response.json()["error"]
    assert (error["code"], error.get("param"), error["type"]) == (
        code,
        param,
        "invalid_request_error",
    )
    assert "s3cr3t-value" not in response.text
    assert service_calls == []


async def test_missing_query_is_invalid_parameter(app_client: httpx.AsyncClient) -> None:
    response = await app_client.get("/local/search")

    assert response.status_code == 400
    assert response.json()["error"]["code"] == "invalid_parameter"
    assert response.json()["error"]["param"] == "query"


@pytest.mark.parametrize(("method", "path"), [("GET", "/nope"), ("GET", "/mcp/tools/call")])
async def test_unknown_url(app_client: httpx.AsyncClient, method: str, path: str) -> None:
    response = await app_client.request(method, path)

    assert response.status_code == 404
    assert response.json()["error"]["code"] == "unknown_url"


async def test_api_error_keeps_status_and_code(
    app_client: httpx.AsyncClient, fake_local_models: FakeLocalModels
) -> None:
    fake_local_models.error = ApiError(404, "no local model missing", code="local_model_not_found")

    response = await app_client.delete("/local/models/missing")

    assert response.status_code == 404
    assert response.json() == {
        "error": {
            "message": "no local model missing",
            "type": "invalid_request_error",
            "code": "local_model_not_found",
        }
    }


async def test_internal_error_hides_details(
    app_client: httpx.AsyncClient, fake_local_models: FakeLocalModels
) -> None:
    fake_local_models.error = RuntimeError("secret")

    response = await app_client.get("/local/search", params={"query": "x"})

    assert response.status_code == 500
    assert response.json()["error"]["code"] == "internal_error"
    assert response.json()["error"]["type"] == "api_error"
    assert "secret" not in response.text


async def test_lifespan_starts_catalog_and_closes_everything(
    deps: Deps, fake_catalog: FakeCatalog, service_calls: Calls
) -> None:
    app = create_app(deps)

    async with app.router.lifespan_context(app):
        assert fake_catalog.started
        assert service_calls == []

    assert sorted(service_calls[:3]) == [
        ("catalog.aclose",),
        ("local_models.aclose",),
        ("mcp.aclose",),
    ]
    assert service_calls[3:] == [("runtimes.aclose",)]
    assert deps.http.is_closed


# The core sends SIGKILL 5 s after SIGTERM: the final pull statuses must not wait for
# the MCP servers' own SIGTERM -> SIGKILL, and runtimes and the shared client go last.
async def test_services_close_while_mcp_servers_stop(
    deps: Deps,
    fake_mcp: FakeMcp,
    fake_local_models: FakeLocalModels,
    fake_catalog: FakeCatalog,
    service_calls: Calls,
) -> None:
    app = create_app(deps)
    fake_mcp.close_hold = anyio.Event()

    async def release_mcp_when_others_closed() -> None:
        await fake_local_models.closed.wait()
        await fake_catalog.closed.wait()
        assert ("runtimes.aclose",) not in service_calls
        assert not deps.http.is_closed
        assert fake_mcp.close_hold is not None
        fake_mcp.close_hold.set()

    with anyio.fail_after(2):
        async with anyio.create_task_group() as tg, app.router.lifespan_context(app):
            tg.start_soon(release_mcp_when_others_closed)

    assert service_calls[-1] == ("runtimes.aclose",)
    assert deps.http.is_closed


async def test_failing_close_does_not_keep_others_open(
    deps: Deps, fake_mcp: FakeMcp, service_calls: Calls
) -> None:
    app = create_app(deps)
    fake_mcp.close_error = RuntimeError("cannot stop")

    async with app.router.lifespan_context(app):
        pass

    assert {call[0] for call in service_calls} == {
        "mcp.aclose",
        "local_models.aclose",
        "catalog.aclose",
        "runtimes.aclose",
    }
    assert deps.http.is_closed


async def test_http_exception_keeps_its_status(deps: Deps) -> None:
    app = create_app(deps)

    @app.get("/teapot")
    async def teapot() -> None:
        raise HTTPException(418, "short and stout")

    transport = httpx.ASGITransport(app)
    headers = {"Authorization": f"Bearer {deps.settings.core_token}"}
    async with httpx.AsyncClient(transport=transport, base_url="http://t", headers=headers) as c:
        response = await c.get("/teapot")

    assert response.status_code == 418
    assert response.json()["error"]["message"] == "short and stout"


async def test_real_wiring_serves_health(settings: Settings) -> None:
    app = create_app(build_deps(settings))
    transport = httpx.ASGITransport(app)

    async with (
        app.router.lifespan_context(app),
        httpx.AsyncClient(transport=transport, base_url="http://integrations.test") as client,
    ):
        response = await client.get(
            "/health", headers={"Authorization": f"Bearer {settings.core_token}"}
        )

    assert response.json() == {"status": "ok"}
