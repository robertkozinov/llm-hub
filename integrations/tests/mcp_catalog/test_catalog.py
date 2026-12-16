import contextlib
import copy
import logging
import shlex
from collections.abc import AsyncIterator, Callable
from typing import Any

import anyio
import httpx
import pytest

from llmhub_integrations.app import Deps
from tests.fakes.fake_core import FakeCore
from tests.mcp_catalog.conftest import (
    ALL_VERSIONS,
    NOT_IN_REGISTRY,
    PAGE_1,
    PAGE_2,
    RECOMMENDED_IN_REGISTRY,
    Catalogs,
    FakeRegistry,
    Fault,
    Pages,
    load_page,
    pages_of,
)
from tests.waiting import wait_for

Sent = Callable[[], Catalogs]


# The registry and the core are in-process fakes, so a background load has run to its
# end once every task waits on something only the test or the clock can give. Used to
# check that nothing (more) happens; that something does is waited for by `sent`.
async def settle() -> None:
    # Twice: once the last task of a task group ends, the task awaiting the group looks
    # blocked until the loop runs the group's callback.
    for _ in range(2):
        await anyio.wait_all_tasks_blocked()


async def sent(catalogs_sent: Sent, count: int) -> Catalogs:
    """The catalogs the core got, once there are `count` and nothing more is on the way."""
    await wait_for(lambda: len(catalogs_sent()) >= count)
    await settle()
    return catalogs_sent()


NEXT_CURSOR: str = load_page(PAGE_1)["metadata"]["nextCursor"]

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


def with_packages(name: str, packages: object) -> Pages:
    pages = copy.deepcopy(pages_of(PAGE_1, PAGE_2))
    for page in pages.values():
        for item in page["servers"]:
            if item["server"]["name"] == name:
                item["server"]["packages"] = packages
    return pages


@contextlib.asynccontextmanager
async def running(deps: Deps) -> AsyncIterator[None]:
    """The catalog service started, for a test that sets the fakes up first."""
    await deps.catalog.start()
    try:
        yield
    finally:
        await deps.catalog.aclose()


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
    command = by_name((await sent(catalogs_sent, 2))[-1])[registry_name]["run_config"][
        "command_or_url"
    ]
    assert shlex.split(command) == argv


async def test_loads_on_startup(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    recommended, full = await sent(catalogs_sent, 2)

    assert sorted(registry.asked_by_name()) == sorted(RECOMMENDED_IN_REGISTRY | {NOT_IN_REGISTRY})
    assert set(by_name(recommended)) == RECOMMENDED_IN_REGISTRY
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(by_name(full))


# The whole registry takes minutes to read; the recommended servers must not wait for it.
@pytest.mark.parametrize("registry_slow", [True])
async def test_recommended_reach_core_before_full_load(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    [recommended] = await sent(catalogs_sent, 1)

    assert registry.cursors() == [None]
    assert set(by_name(recommended)) == RECOMMENDED_IN_REGISTRY
    assert all(e["is_recommended"] for e in recommended)

    assert registry.hold is not None
    registry.hold.set()

    full = by_name((await sent(catalogs_sent, 2))[1])
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(full)
    assert {n for n, e in full.items() if e["is_recommended"]} == RECOMMENDED_IN_REGISTRY


@pytest.mark.parametrize("recommended", [frozenset(f"io.example/server-{i}" for i in range(20))])
@pytest.mark.parametrize("registry_by_name_slow", [True])
async def test_asks_for_recommended_a_few_at_once(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    recommended: frozenset[str],
    recommended_concurrency: int,
) -> None:
    await wait_for(lambda: registry.by_name_in_flight == recommended_concurrency)
    await settle()
    assert registry.by_name_in_flight == recommended_concurrency

    assert registry.by_name_hold is not None
    registry.by_name_hold.set()
    await wait_for(lambda: len(registry.asked_by_name()) == len(recommended))

    assert registry.max_by_name_in_flight == recommended_concurrency
    assert set(registry.asked_by_name()) == recommended


# The catalog lives in the core's database across runs of serve: the recommended alone
# would replace it, and stay so if this run's full load never ends.
@pytest.mark.parametrize("registry_faults", [{NEXT_CURSOR: [404]}])
async def test_saved_catalog_is_not_replaced_by_recommended(
    registry: FakeRegistry,
    fake_core: FakeCore,
    catalogs_sent: Sent,
    deps: Deps,
) -> None:
    saved = [
        {
            "registry_name": name,
            "version": "1.0.0",
            "description": "",
            "package_type": "npm",
            "is_recommended": name in RECOMMENDED_IN_REGISTRY,
            "run_config": None,
        }
        for name in [FIRST_PAGE_SERVER, *sorted(RECOMMENDED_IN_REGISTRY)]
    ]
    fake_core.catalog = copy.deepcopy(saved)

    async with running(deps):
        await wait_for(lambda: NEXT_CURSOR in registry.cursors())
        await settle()

    assert catalogs_sent() == []
    assert registry.asked_by_name() == []
    assert fake_core.catalog == saved


async def test_core_unreadable_skips_recommended(
    registry: FakeRegistry, fake_core: FakeCore, catalogs_sent: Sent, deps: Deps
) -> None:
    fake_core.catalog_read_fails_with = 500

    async with running(deps):
        [full] = await sent(catalogs_sent, 1)

    assert registry.asked_by_name() == []
    assert FIRST_PAGE_SERVER in by_name(full)


# A registry that fails one request is likely to fail the next: the recommended step
# stops at once, and the full load (with its retries) starts.
@pytest.mark.parametrize("recommended_concurrency", [1])
@pytest.mark.parametrize(
    "by_name_fault",
    [httpx.ConnectError("connection refused"), 503, 429],
    ids=["network", "503", "429"],
)
async def test_recommended_step_stops_at_first_registry_failure(
    registry: FakeRegistry,
    catalogs_sent: Sent,
    deps: Deps,
    by_name_fault: Fault,
) -> None:
    registry.by_name_fault = by_name_fault

    async with running(deps):
        [full] = await sent(catalogs_sent, 1)

    assert len(registry.asked_by_name()) == 1
    assert FIRST_PAGE_SERVER in by_name(full)


@pytest.mark.parametrize(
    "registry_pages",
    [with_packages("io.github.modelcontextprotocol/server-time", "not a list")],
    ids=["invalid-record"],
)
async def test_skips_recommended_registry_cannot_give(
    app_client: httpx.AsyncClient, catalogs_sent: Sent
) -> None:
    recommended, _ = await sent(catalogs_sent, 2)

    assert set(by_name(recommended)) == RECOMMENDED_IN_REGISTRY - {
        "io.github.modelcontextprotocol/server-time"
    }


async def test_skips_recommended_with_client_error(
    registry: FakeRegistry, catalogs_sent: Sent, deps: Deps
) -> None:
    registry.name_faults["io.github.modelcontextprotocol/server-time"] = 400

    async with running(deps):
        recommended, _ = await sent(catalogs_sent, 2)

    assert set(by_name(recommended)) == RECOMMENDED_IN_REGISTRY - {
        "io.github.modelcontextprotocol/server-time"
    }


@pytest.mark.parametrize("registry_by_name_slow", [True])
async def test_refresh_during_recommended_step_is_one_load(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    await wait_for(registry.asked_by_name)
    assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202

    assert registry.by_name_hold is not None
    registry.by_name_hold.set()

    assert len(await sent(catalogs_sent, 2)) == 2
    assert registry.cursors() == [None, NEXT_CURSOR]


@pytest.mark.parametrize("registry_by_name_slow", [True])
async def test_close_during_recommended_step_sends_nothing(
    app_client: httpx.AsyncClient, deps: Deps, registry: FakeRegistry, fake_core: FakeCore
) -> None:
    await wait_for(registry.asked_by_name)

    with anyio.fail_after(1):
        await deps.catalog.aclose()
    assert registry.by_name_hold is not None
    registry.by_name_hold.set()
    await settle()

    assert fake_core.calls == []


async def test_refresh_sends_catalog_to_core(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    fake_core: FakeCore,
    catalogs_sent: Sent,
) -> None:
    await sent(catalogs_sent, 2)
    fake_core.calls.clear()
    registry.requests.clear()

    response = await app_client.post("/mcp/catalog/refresh")
    assert response.status_code == 202

    # The core has a catalog by now: the recommended alone would hide the rest from
    # search for the minutes the registry takes to read.
    [full] = await sent(catalogs_sent, 1)
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(by_name(full))
    assert registry.asked_by_name() == []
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
    entry = by_name((await sent(catalogs_sent, 2))[-1]).get(registry_name)
    if expected is None:
        assert entry is None
    else:
        assert entry is not None
        assert {k: entry[k] for k in expected} == expected


@pytest.mark.parametrize("registry_pages", [pages_of(ALL_VERSIONS)])
async def test_keeps_only_latest_version(
    app_client: httpx.AsyncClient, catalogs_sent: Sent
) -> None:
    entries = (await sent(catalogs_sent, 2))[-1]
    assert sorted((e["registry_name"], e["version"]) for e in entries) == [
        ("io.github.modelcontextprotocol/server-memory", "2.2.3"),
        ("io.github.modelcontextprotocol/server-time", "2026.12.5"),
    ]


@pytest.mark.parametrize("registry_pages", [pages_of(ALL_VERSIONS)])
async def test_recommended_are_latest_versions(
    app_client: httpx.AsyncClient, catalogs_sent: Sent
) -> None:
    entries = (await sent(catalogs_sent, 2))[0]
    assert sorted((e["registry_name"], e["version"]) for e in entries) == [
        ("io.github.modelcontextprotocol/server-memory", "2.2.3"),
        ("io.github.modelcontextprotocol/server-time", "2026.12.5"),
    ]


async def test_marks_recommended(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    entries = (await sent(catalogs_sent, 2))[-1]
    assert {e["registry_name"] for e in entries if e["is_recommended"]} == RECOMMENDED_IN_REGISTRY


@pytest.mark.parametrize("registry_pages", [with_broken_server("ai.achromat/mcp-server")])
async def test_skips_invalid_server(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    names = set(by_name((await sent(catalogs_sent, 2))[-1]))
    assert "ai.achromat/mcp-server" not in names
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= names


@pytest.mark.parametrize(
    "registry_faults",
    [{NEXT_CURSOR: [503]}, {NEXT_CURSOR: [httpx.ReadTimeout("timed out"), 429, 502]}],
    ids=["503-once", "three-in-a-row"],
)
async def test_retries_failed_page(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    catalogs = await sent(catalogs_sent, 2)

    assert len(catalogs) == 2
    assert {FIRST_PAGE_SERVER, LAST_PAGE_SERVER} <= set(by_name(catalogs[-1]))


# The registry asks for a pause on 429: it is kept, up to a minute, and a little more is
# added, so that clients told the same pause do not all come back at once.
@pytest.mark.parametrize(
    ("registry_faults", "least", "most"),
    [
        ({NEXT_CURSOR: [httpx.Response(429, headers={"Retry-After": "7"})]}, 7, 7 * 1.25),
        ({NEXT_CURSOR: [httpx.Response(429, headers={"Retry-After": "3600"})]}, 60, 60),
        ({NEXT_CURSOR: [httpx.Response(429)]}, 0, 0),
    ],
    ids=["retry-after", "retry-after-capped", "no-retry-after"],
)
async def test_waits_as_registry_asks_on_429(
    app_client: httpx.AsyncClient,
    catalogs_sent: Sent,
    sleeps: list[float],
    least: float,
    most: float,
) -> None:
    await sent(catalogs_sent, 2)

    [pause] = sleeps
    assert least <= pause <= most


# Three retries after a 5xx; a 4xx will not change on retry.
@pytest.mark.parametrize(
    ("registry_faults", "tries"),
    [({NEXT_CURSOR: [500] * 10}, 4), ({NEXT_CURSOR: [404]}, 1)],
    ids=["second-page-always-500", "second-page-404"],
)
async def test_failed_full_load_keeps_recommended(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent, tries: int
) -> None:
    [recommended] = await sent(catalogs_sent, 1)
    assert set(by_name(recommended)) == RECOMMENDED_IN_REGISTRY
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

    # Nothing found is no catalog: an empty one would wipe what the core has.
    assert registry.requests != []
    assert fake_core.calls == []
    # The failed load does not block the next one.
    registry.fault = None
    assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
    assert len(await sent(catalogs_sent, 1)) == 1


@pytest.mark.parametrize("core_fault", [500])
async def test_core_error_does_not_stop_refreshes(
    app_client: httpx.AsyncClient, fake_core: FakeCore, catalogs_sent: Sent
) -> None:
    await settle()
    assert catalogs_sent() == []

    fake_core.fail_with = None
    assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
    assert len(await sent(catalogs_sent, 1)) == 1


@pytest.mark.parametrize("registry_slow", [True])
async def test_refresh_endpoint_returns_202_and_dedups(
    app_client: httpx.AsyncClient,
    registry: FakeRegistry,
    catalogs_sent: Sent,
) -> None:
    # The startup load is waiting on the registry; both refreshes come while it does.
    await settle()
    assert len(registry.page_requests()) == 1
    for _ in range(2):
        with anyio.fail_after(1):
            assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202

    assert registry.hold is not None
    registry.hold.set()

    assert len(await sent(catalogs_sent, 2)) == 2
    assert len(registry.page_requests()) == 2


@pytest.mark.parametrize("registry_slow", [True])
async def test_close_stops_slow_load(
    app_client: httpx.AsyncClient, deps: Deps, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    await sent(catalogs_sent, 1)

    with anyio.fail_after(1):
        await deps.catalog.aclose()
    assert registry.hold is not None
    registry.hold.set()
    await settle()

    assert len(catalogs_sent()) == 1


@pytest.mark.parametrize("refresh_interval", [0.01])
async def test_reloads_on_schedule(app_client: httpx.AsyncClient, catalogs_sent: Sent) -> None:
    # The start sends the recommended servers, then the whole catalog; a scheduled
    # reload sends the whole catalog only.
    await wait_for(lambda: len(catalogs_sent()) >= 4)

    assert set(by_name(catalogs_sent()[0])) == RECOMMENDED_IN_REGISTRY
    assert all(FIRST_PAGE_SERVER in by_name(c) for c in catalogs_sent()[1:])


# A day between loads, but a failed one is tried again soon.
@pytest.mark.parametrize(("registry_fault", "failure_retry"), [(503, 0.01)])
async def test_retries_soon_after_failed_load(
    app_client: httpx.AsyncClient, registry: FakeRegistry, catalogs_sent: Sent
) -> None:
    await settle()
    assert catalogs_sent() == []

    registry.fault = None

    [full] = await sent(catalogs_sent, 1)
    assert FIRST_PAGE_SERVER in by_name(full)


@pytest.mark.parametrize("body_warn_bytes", [1000])
async def test_warns_about_large_catalog(
    app_client: httpx.AsyncClient, catalogs_sent: Sent, caplog: pytest.LogCaptureFixture
) -> None:
    await sent(catalogs_sent, 2)
    caplog.clear()

    with caplog.at_level(logging.WARNING):
        assert (await app_client.post("/mcp/catalog/refresh")).status_code == 202
        await sent(catalogs_sent, 3)

    assert len(catalogs_sent()) == 3
    assert any("bytes" in r.getMessage() for r in caplog.records)
