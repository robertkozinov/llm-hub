import json
from collections.abc import Callable
from dataclasses import dataclass, field, replace
from pathlib import Path
from typing import Any

import anyio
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
# An int is answered as that HTTP status; an exception is raised instead of answering,
# as on a network error.
Fault = int | httpx.HTTPError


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
    """MCP Registry over httpx.MockTransport: serves pages by cursor, records requests."""

    pages: Pages
    # Every request fails so, as on a registry that is down.
    fault: Fault | None = None
    # Requests for a cursor fail so, one fault per request, then the page is served.
    faults: dict[str | None, list[Fault]] = field(default_factory=dict)
    # Set: every answer waits for it, as a slow registry would.
    hold: anyio.Event | None = None
    requests: list[httpx.Request] = field(default_factory=list)

    async def handle(self, request: httpx.Request) -> httpx.Response:
        self.requests.append(request)
        if self.hold is not None:
            await self.hold.wait()
        cursor = request.url.params.get("cursor")
        queued = self.faults.get(cursor)
        fault = queued.pop(0) if queued else self.fault
        if isinstance(fault, httpx.HTTPError):
            raise fault
        if fault is not None:
            return httpx.Response(fault, text="registry failed on purpose")
        return httpx.Response(200, json=self.pages[cursor])

    def cursors(self) -> list[str | None]:
        return [r.url.params.get("cursor") for r in self.requests]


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
def registry(
    registry_pages: Pages,
    registry_fault: Fault | None,
    registry_faults: dict[str | None, list[Fault]],
    registry_slow: bool,
) -> FakeRegistry:
    return FakeRegistry(
        registry_pages, registry_fault, registry_faults, anyio.Event() if registry_slow else None
    )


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
