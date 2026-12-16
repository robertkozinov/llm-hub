import json
import re
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field, replace
from pathlib import Path
from typing import Any
from urllib.parse import unquote

import anyio
import anyio.lowlevel
import httpx
import pytest

from llmhub_integrations.app import Deps
from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.mcp_catalog.service import CatalogService
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings
from tests.fakes.fake_core import FakeCore
from tests.fakes.fake_services import FakeLocalModels, FakeMcp
from tests.fakes.mock_http import MockHttpFactory

FIXTURES = Path(__file__).parent.parent / "fixtures" / "registry"

# Trimmed real answers of GET /v0/servers?limit=100&version=latest: the first page
# ends with the cursor the registry gave, the second one is the last page.
PAGE_1 = "servers_page1.json"
PAGE_2 = "servers_page2.json"
# Every version of a few servers, as GET /v0/servers without version=latest returns them.
ALL_VERSIONS = "servers_all_versions.json"


Pages = dict[str | None, dict[str, Any]]
# An int is answered as that HTTP status, a response as is; an exception is raised
# instead of answering, as on a network error.
Fault = int | httpx.Response | httpx.HTTPError


def load_page(name: str) -> dict[str, Any]:
    page: dict[str, Any] = json.loads((FIXTURES / name).read_text())
    return page


def pages_of(*names: str) -> Pages:
    """Pages keyed by the cursor that asks for them: the first by none."""
    pages: Pages = {}
    cursor: str | None = None
    for name in names:
        page = load_page(name)
        pages[cursor] = page
        cursor = page["metadata"].get("nextCursor")
    return pages


@dataclass
class FakeRegistry:
    """MCP Registry over httpx.MockTransport: serves pages by cursor and the latest version
    of a server by name, records requests."""

    pages: Pages
    # Every request fails so, as on a registry that is down.
    fault: Fault | None = None
    # Page requests for a cursor fail so, one fault per request, then the page is served.
    faults: dict[str | None, list[Fault]] = field(default_factory=dict)
    # Set: every page answer waits for it, as a registry read for minutes would.
    hold: anyio.Event | None = None
    # Requests by name fail so: all of them, or those for one name.
    by_name_fault: Fault | None = None
    name_faults: dict[str, Fault] = field(default_factory=dict)
    # Set: every answer by name waits for it.
    by_name_hold: anyio.Event | None = None
    requests: list[httpx.Request] = field(default_factory=list)
    by_name_in_flight: int = 0
    max_by_name_in_flight: int = 0

    async def handle(self, request: httpx.Request) -> httpx.Response:
        self.requests.append(request)
        name = _asked_name(request)
        if name is not None:
            return await self._by_name(name)
        if self.hold is not None:
            await self.hold.wait()
        cursor = request.url.params.get("cursor")
        queued = self.faults.get(cursor)
        return _answer(queued.pop(0) if queued else self.fault, self.pages.get(cursor))

    async def _by_name(self, name: str) -> httpx.Response:
        self.by_name_in_flight += 1
        self.max_by_name_in_flight = max(self.max_by_name_in_flight, self.by_name_in_flight)
        try:
            if self.by_name_hold is not None:
                await self.by_name_hold.wait()
        finally:
            self.by_name_in_flight -= 1
        fault = self.name_faults.get(name, self.by_name_fault or self.fault)
        found = [
            item
            for page in self.pages.values()
            for item in page["servers"]
            if item["server"].get("name") == name and _is_latest(item)
        ]
        if fault is None and not found:
            return httpx.Response(404, json={"title": "Not Found", "status": 404})
        return _answer(fault, found[-1] if found else None)

    def page_requests(self) -> list[httpx.Request]:
        return [r for r in self.requests if _asked_name(r) is None]

    def cursors(self) -> list[str | None]:
        return [r.url.params.get("cursor") for r in self.page_requests()]

    def asked_by_name(self) -> list[str]:
        return [n for r in self.requests if (n := _asked_name(r)) is not None]


_BY_NAME = re.compile(r"^/v0/servers/([^/]+)/versions/latest$")


def _asked_name(request: httpx.Request) -> str | None:
    # raw_path: the name's "/" is sent as %2F, which url.path would decode.
    match = _BY_NAME.match(request.url.raw_path.decode().split("?")[0])
    return unquote(match[1]) if match else None


def _answer(fault: Fault | None, body: object) -> httpx.Response:
    if isinstance(fault, httpx.HTTPError):
        raise fault
    if isinstance(fault, httpx.Response):
        return fault
    if fault is not None:
        return httpx.Response(fault, text="registry failed on purpose")
    return httpx.Response(200, json=body)


def _is_latest(item: dict[str, Any]) -> bool:
    official = item.get("_meta", {}).get("io.modelcontextprotocol.registry/official", {})
    return bool(official.get("isLatest", True))


# The registry's state is set before the app starts, because the app loads the
# catalog on startup: a test that needs another one parametrizes these by name.
@pytest.fixture
def registry_pages() -> Pages:
    return pages_of(PAGE_1, PAGE_2)


@pytest.fixture
def registry_fault() -> Fault | None:
    return None


@pytest.fixture
def registry_faults() -> dict[str | None, list[Fault]]:
    return {}


@pytest.fixture
def registry_slow() -> bool:
    return False


@pytest.fixture
def registry_by_name_slow() -> bool:
    return False


@pytest.fixture
def registry(
    registry_pages: Pages,
    registry_fault: Fault | None,
    registry_faults: dict[str | None, list[Fault]],
    registry_slow: bool,
    registry_by_name_slow: bool,
) -> FakeRegistry:
    return FakeRegistry(
        registry_pages,
        registry_fault,
        registry_faults,
        hold=anyio.Event() if registry_slow else None,
        by_name_hold=anyio.Event() if registry_by_name_slow else None,
    )


# Servers of the fixture pages, plus one the registry does not have.
RECOMMENDED_IN_REGISTRY = frozenset(
    {
        "io.github.modelcontextprotocol/server-fetch",
        "io.github.modelcontextprotocol/server-git",
        "io.github.modelcontextprotocol/server-memory",
        "io.github.modelcontextprotocol/server-time",
        "io.github.modelcontextprotocol/server-sequential-thinking",
        "io.github.microsoft/playwright-mcp",
        "io.github.upstash/context7",
    }
)
NOT_IN_REGISTRY = "io.github.example/gone-from-registry"


@pytest.fixture
def recommended() -> frozenset[str]:
    return RECOMMENDED_IN_REGISTRY | {NOT_IN_REGISTRY}


@pytest.fixture
def recommended_concurrency() -> int:
    return 8


@pytest.fixture
def sleeps() -> list[float]:
    """Pauses the registry client took between retries, in order."""
    return []


@pytest.fixture
def registry_sleep(sleeps: list[float]) -> Callable[[float], Awaitable[None]]:
    # Recorded, not waited: a test checks the pause, it does not sit through it.
    async def sleep(seconds: float) -> None:
        sleeps.append(seconds)
        await anyio.lowlevel.checkpoint()

    return sleep


@pytest.fixture
def core_fault() -> int | None:
    return None


@pytest.fixture
def fake_core(settings: Settings, core_fault: int | None) -> FakeCore:
    core = FakeCore(token=settings.core_token)
    core.fail_with = core_fault
    return core


@pytest.fixture
def refresh_interval() -> float:
    return 86400


@pytest.fixture
def failure_retry() -> float:
    return 86400


@pytest.fixture
def body_warn_bytes() -> int:
    return 28 * 1024 * 1024


@pytest.fixture
def deps(
    settings: Settings,
    core_http: httpx.AsyncClient,
    core_client: CoreClient,
    mock_http: MockHttpFactory,
    registry: FakeRegistry,
    refresh_interval: float,
    failure_retry: float,
    body_warn_bytes: int,
    recommended: frozenset[str],
    recommended_concurrency: int,
    registry_sleep: Callable[[float], Awaitable[None]],
    fake_mcp: FakeMcp,
    fake_local_models: FakeLocalModels,
    fake_runtimes: RuntimesPort,
) -> Deps:
    catalog_settings = replace(
        settings,
        registry_url="https://registry.test",
        catalog_refresh_interval_s=refresh_interval,
    )
    return Deps(
        settings=catalog_settings,
        http=core_http,
        core=core_client,
        catalog=CatalogService(
            catalog_settings,
            mock_http(registry.handle),
            core_client,
            # Retries keep their number, not their pauses: a test waits for none of them.
            retry_delays_s=(0, 0, 0),
            failure_retry_s=failure_retry,
            body_warn_bytes=body_warn_bytes,
            recommended=recommended,
            recommended_concurrency=recommended_concurrency,
            sleep=registry_sleep,
        ),
        mcp=fake_mcp,
        local_models=fake_local_models,
        runtimes=fake_runtimes,
    )


Catalogs = list[list[dict[str, Any]]]


@pytest.fixture
def catalogs_sent(fake_core: FakeCore) -> Callable[[], Catalogs]:
    """Entries of every PUT /internal/mcp/catalog the core got, in order."""

    def sent() -> Catalogs:
        return [
            body["entries"]
            for method, path, body in fake_core.calls
            if (method, path) == ("PUT", "/internal/mcp/catalog")
        ]

    return sent
