import copy
import logging
import shlex
from collections.abc import Callable
from typing import Any

import anyio
import httpx
import pytest

from llmhub_integrations.app import Deps
from tests.fakes.fake_core import FakeCore
from tests.mcp_catalog.conftest import (
    ALL_VERSIONS,
    PAGE_1,
    PAGE_2,
    Catalogs,
    FakeRegistry,
    Pages,
    load_page,
    pages_of,
)
from tests.waiting import wait_for

Sent = Callable[[], Catalogs]

# The registry and the core are in-process fakes, so a background load has run to its
# end once every task waits on something only the test or the clock can give.
settle = anyio.wait_all_tasks_blocked

NEXT_CURSOR: str = load_page(PAGE_1)["metadata"]["nextCursor"]

RECOMMENDED = {
    "io.github.modelcontextprotocol/server-fetch",
    "io.github.modelcontextprotocol/server-git",
    "io.github.modelcontextprotocol/server-memory",
    "io.github.modelcontextprotocol/server-time",
    "io.github.modelcontextprotocol/server-sequential-thinking",
    "io.github.microsoft/playwright-mcp",
    "io.github.upstash/context7",
}

FIRST_PAGE_SERVER = "ai.2kw/mcp-server"
LAST_PAGE_SERVER = "io.github.modelcontextprotocol/server-fetch"


def by_name(entries: list[dict[str, Any]]) -> dict[str, dict[str, Any]]:
    return {e["registry_name"]: e for e in entries}


def with_broken_server(name: str) -> Pages:
    pages = copy.deepcopy(pages_of(PAGE_1, PAGE_2))
    for item in pages[None]["servers"]:
        if item["server"]["name"] == name:
            del item["server"]["name"]
    return pages


def with_version(name: str, version: str) -> Pages:
    pages = copy.deepcopy(pages_of(PAGE_1, PAGE_2))
    for page in pages.values():
        for item in page["servers"]:
            if item["server"]["name"] == name:
                item["server"]["packages"][0]["version"] = version
    return pages


ODD_VERSION = "1.0 beta'; rm -rf ~"


@pytest.mark.parametrize(
    ("registry_pages", "registry_name", "argv"),
    [
        (
            with_version("ai.2kw/mcp-server", ODD_VERSION),
            "ai.2kw/mcp-server",
            ["npx", "-y", f"@2kw/ai-mcp-server@{ODD_VERSION}"],
        ),
        (
            with_version("io.github.modelcontextprotocol/server-fetch", ODD_VERSION),
            "io.github.modelcontextprotocol/server-fetch",
            ["uvx", f"mcp-server-fetch@{ODD_VERSION}"],
        ),
    ],
    ids=["npm", "pypi"],
)
async def test_command_keeps_odd_version_one_argument(
    app_client: httpx.AsyncClient, catalogs_sent: Sent, registry_name: str, argv: list[str]
) -> None:
    """The service splits command_or_url with shlex: what the registry sends stays one argument."""
    await settle()

    command = by_name(catalogs_sent()[0])[registry_name]["run_config"]["command_or_url"]
    assert shlex.split(command) == argv


async def test_loads_on_startup(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    await settle()

    assert len(catalogs_sent()) == 1
    assert LAST_PAGE_SERVER in by_name(catalogs_sent()[0])


async def test_refresh_sends_catalog_to_core(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    fake_core: FakeCore,
    catalogs_sent: Sent,
) -> None:
    await settle()
    fake_core.calls.clear()
    registry.requests.clear()

    response = await app_client.post("/mcp/catalog/refresh")
    assert response.status_code == 202
    await settle()

    assert len(catalogs_sent()) == 1
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(by_name(catalogs_sent()[0]))
    assert registry.cursors() == [None, NEXT_CURSOR]


@pytest.mark.parametrize(
    ("registry_name", "expected"),
    [
        pytest.param(
            "ai.2kw/mcp-server",
            {
                "version": "8.5.3",
                "package_type": "npm",
                "run_config": {
                    "transport": "stdio",
                    "command_or_url": "npx -y @2kw/ai-mcp-server@8.5.3",
                    "env_keys": ["AI_2KW_API_KEY", "AI_2KW_BASE_URL", "AI_2KW_MEMORY"],
                },
            },
            id="npm",
        ),
        pytest.param(
            "io.github.modelcontextprotocol/server-fetch",
            {
                "version": "2026.12.11",
                "package_type": "pypi",
                "run_config": {
                    "transport": "stdio",
                    "command_or_url": "uvx mcp-server-fetch@2026.12.11",
                    "env_keys": [],
                },
            },
            id="pypi",
        ),
        # Remote servers nearly all want OAuth, which neither the service nor the core
        # does; the user adds one by its URL instead.
        pytest.param("ac.compare/air-conditioners", None, id="remote-only"),
        pytest.param("io.github.github/github-mcp-server", None, id="oci-and-remote"),
        # The version is the package's: the server record's one may be ahead of it.
        pytest.param(
            "ai.achromat/mcp-server",
            {
                "version": "0.1.6",
                "package_type": "npm",
                "run_config": {
                    "transport": "stdio",
                    "command_or_url": "npx -y @achromat-ai/mcp-server@0.1.6",
                    "env_keys": ["ACHROMAT_AGENT_KEY_FILE", "ACHROMAT_BASE_URL", "ACHROMAT_REF"],
                },
            },
            id="npm-and-remote",
        ),
        pytest.param("io.github.dockersamples/mcp-docker-release-information", None, id="oci-only"),
        pytest.param("ai.aimentiontracker/mcp", None, id="deprecated"),
        # The core starts a catalog server by command alone: a required argument (here
        # the directories to allow) cannot be given.
        pytest.param("io.github.modelcontextprotocol/server-filesystem", None, id="required-arg"),
    ],
)
async def test_maps_package_types(
    app_client: httpx.AsyncClient,
    catalogs_sent: Sent,
    registry_name: str,
    expected: dict[str, Any] | None,
) -> None:
    await settle()

    entry = by_name(catalogs_sent()[0]).get(registry_name)
    if expected is None:
        assert entry is None
    else:
        assert entry is not None
        assert {k: entry[k] for k in expected} == expected


@pytest.mark.parametrize("registry_pages", [pages_of(ALL_VERSIONS)])
async def test_keeps_only_latest_version(
    app_client: httpx.AsyncClient, catalogs_sent: Sent
) -> None:
    await settle()

    entries = catalogs_sent()[0]
    assert sorted((e["registry_name"], e["version"]) for e in entries) == [
        ("io.github.modelcontextprotocol/server-memory", "2.2.3"),
        ("io.github.modelcontextprotocol/server-time", "2026.12.5"),
    ]


async def test_marks_recommended(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    await settle()

    entries = catalogs_sent()[0]
    assert {e["registry_name"] for e in entries if e["is_recommended"]} == RECOMMENDED


@pytest.mark.parametrize("registry_pages", [with_broken_server("ai.achromat/mcp-server")])
async def test_skips_invalid_server(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    await settle()

    names = set(by_name(catalogs_sent()[0]))
    assert "ai.achromat/mcp-server" not in names
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= names


@pytest.mark.parametrize(
    "registry_faults",
    [{NEXT_CURSOR: [503]}, {NEXT_CURSOR: [httpx.ReadTimeout("timed out"), 429, 502]}],
    ids=["503-once", "three-in-a-row"],
)
async def test_retries_failed_page(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    await settle()

    assert len(catalogs_sent()) == 1
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(by_name(catalogs_sent()[0]))


# Three retries after a 5xx; a 4xx will not change on retry.
@pytest.mark.parametrize(
    ("registry_faults", "tries"),
    [({NEXT_CURSOR: [500] * 10}, 4), ({NEXT_CURSOR: [404]}, 1)],
    ids=["second-page-always-500", "second-page-404"],
)
async def test_failed_page_keeps_core_untouched(
    app_client: httpx.AsyncClient, registry: FakeRegistry, fake_core: FakeCore, tries: int
) -> None:
    await settle()

    assert fake_core.calls == []
    assert registry.cursors().count(NEXT_CURSOR) == tries


@pytest.mark.parametrize(
    "registry_fault",
    [500, 503, httpx.ConnectError("connection refused")],
    ids=["500", "503", "network"],
)
async def test_registry_down_keeps_core_untouched(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    fake_core: FakeCore,
    catalogs_sent: Sent,
) -> None:
    await settle()

    assert registry.requests != []
    assert fake_core.calls == []
    # The failed load does not block the next one.
    registry.fault = None
    assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
    await settle()
    assert len(catalogs_sent()) == 1


@pytest.mark.parametrize("core_fault", [500])
async def test_core_error_does_not_stop_refreshes(
    app_client: httpx.AsyncClient, fake_core: FakeCore, catalogs_sent: Sent
) -> None:
    await settle()
    assert catalogs_sent() == []

    fake_core.fail_with = None
    assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
    await settle()
    assert len(catalogs_sent()) == 1


@pytest.mark.parametrize("registry_slow", [True])
async def test_refresh_endpoint_returns_202_and_dedups(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    catalogs_sent: Sent,
) -> None:
    # The startup load is waiting on the registry; both refreshes come while it does.
    await settle()
    assert len(registry.requests) == 1
    for _ in range(2):
        with anyio.fail_after(1):
            assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202

    assert registry.hold is not None
    registry.hold.set()
    await settle()

    assert len(catalogs_sent()) == 1
    assert len(registry.requests) == 2


@pytest.mark.parametrize("registry_slow", [True])
async def test_close_stops_slow_load(
    app_client: httpx.AsyncClient, deps: Deps, registry: FakeRegistry, fake_core: FakeCore
) -> None:
    await settle()

    with anyio.fail_after(1):
        await deps.catalog.aclose()
    assert registry.hold is not None
    registry.hold.set()
    await settle()

    assert fake_core.calls == []


@pytest.mark.parametrize("refresh_interval", [0.01])
async def test_reloads_on_schedule(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    await wait_for(lambda: len(catalogs_sent()) >= 2)


# A day between loads, but a failed one is tried again soon.
@pytest.mark.parametrize(("registry_fault", "failure_retry"), [(503, 0.01)])
async def test_retries_soon_after_failed_load(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    await settle()
    assert catalogs_sent() == []

    registry.fault = None
    await wait_for(catalogs_sent)

    assert len(catalogs_sent()) == 1


@pytest.mark.parametrize("body_warn_bytes", [1000])
async def test_warns_about_large_catalog(
    app_client: httpx.AsyncClient, catalogs_sent: Sent, caplog: pytest.LogCaptureFixture
) -> None:
    await settle()
    caplog.clear()

    with caplog.at_level(logging.WARNING):
        assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
        await settle()

    assert len(catalogs_sent()) == 2
    assert any("bytes" in r.getMessage() for r in caplog.records)
