from collections.abc import AsyncIterator
from pathlib import Path

import httpx
import pytest

from llmhub_integrations.app import Deps, create_app
from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings
from tests.fakes.fake_core import FakeCore
from tests.fakes.fake_services import (
    Calls,
    FakeCatalog,
    FakeLocalModels,
    FakeMcp,
    FakeRuntimes,
)
from tests.fakes.mock_http import MockHandler, MockHttpFactory


@pytest.fixture
def settings(tmp_path: Path) -> Settings:
    return Settings(
        core_url="http://core.test",
        core_token="test-service-token",
        data_dir=tmp_path,
        # Nothing listens at core.test: the watch would stop the test run with SIGTERM.
        # Its own tests set a short interval and a real socket.
        core_watch_interval_s=86400,
    )


@pytest.fixture
def fake_core(settings: Settings) -> FakeCore:
    return FakeCore(token=settings.core_token)


@pytest.fixture
async def core_http(fake_core: FakeCore) -> AsyncIterator[httpx.AsyncClient]:
    async with httpx.AsyncClient(transport=httpx.ASGITransport(fake_core.app)) as client:
        yield client


@pytest.fixture
def core_client(core_http: httpx.AsyncClient, settings: Settings) -> CoreClient:
    return CoreClient(core_http, settings.core_url, settings.core_token)


@pytest.fixture
async def mock_http() -> AsyncIterator[MockHttpFactory]:
    """An httpx client per handler, for the outside services (HF, MCP Registry, Ollama)."""
    clients: list[httpx.AsyncClient] = []

    def make(handler: MockHandler) -> httpx.AsyncClient:
        client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
        clients.append(client)
        return client

    yield make
    for client in clients:
        await client.aclose()


@pytest.fixture
def service_calls() -> Calls:
    return []


@pytest.fixture
def fake_catalog(service_calls: Calls) -> FakeCatalog:
    return FakeCatalog(service_calls)


@pytest.fixture
def fake_mcp(service_calls: Calls) -> FakeMcp:
    return FakeMcp(service_calls)


@pytest.fixture
def fake_local_models(service_calls: Calls) -> FakeLocalModels:
    return FakeLocalModels(service_calls)


@pytest.fixture
def fake_runtimes(service_calls: Calls) -> RuntimesPort:
    return FakeRuntimes(service_calls)


# An area's tests override this fixture in their own conftest.py to put the real
# service of that area behind the HTTP layer.
@pytest.fixture
def deps(
    settings: Settings,
    core_http: httpx.AsyncClient,
    core_client: CoreClient,
    fake_catalog: FakeCatalog,
    fake_mcp: FakeMcp,
    fake_local_models: FakeLocalModels,
    fake_runtimes: RuntimesPort,
) -> Deps:
    return Deps(
        settings=settings,
        http=core_http,
        core=core_client,
        catalog=fake_catalog,
        mcp=fake_mcp,
        local_models=fake_local_models,
        runtimes=fake_runtimes,
    )


@pytest.fixture
async def app_client(deps: Deps) -> AsyncIterator[httpx.AsyncClient]:
    """The service as the core sees it: lifespan run, the service password sent."""
    app = create_app(deps)
    transport = httpx.ASGITransport(app)
    headers = {"Authorization": f"Bearer {deps.settings.core_token}"}
    async with (
        app.router.lifespan_context(app),
        httpx.AsyncClient(
            transport=transport, base_url="http://integrations.test", headers=headers
        ) as client,
    ):
        yield client
