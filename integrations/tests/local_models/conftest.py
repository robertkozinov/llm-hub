import dataclasses

import httpx
import pytest

from llmhub_integrations.app import Deps
from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.local_models.service import LocalModels
from llmhub_integrations.runtimes.service import Runtimes
from llmhub_integrations.settings import Settings
from tests.fakes.fake_services import FakeCatalog, FakeMcp
from tests.fakes.mock_http import MockHttpFactory
from tests.local_models.fake_outside import FakeOutside
from tests.runtimes.fake_system import FakeSystem


@pytest.fixture
def status_interval() -> float:
    """No throttling unless a test asks for it, so every progress line is a status."""
    return 0.0


@pytest.fixture
def settings(settings: Settings, status_interval: float) -> Settings:
    return dataclasses.replace(settings, status_min_interval_s=status_interval)


@pytest.fixture
def outside(settings: Settings) -> FakeOutside:
    return FakeOutside(settings)


@pytest.fixture
def system() -> FakeSystem:
    """A machine with Ollama running; tests that need it gone change this one."""
    return FakeSystem(ollama_running=True)


@pytest.fixture
def deps(
    settings: Settings,
    core_http: httpx.AsyncClient,
    core_client: CoreClient,
    mock_http: MockHttpFactory,
    outside: FakeOutside,
    fake_catalog: FakeCatalog,
    fake_mcp: FakeMcp,
    system: FakeSystem,
) -> Deps:
    http = mock_http(outside.handle)
    # Pull tests follow the macOS path, where the service downloads Ollama itself.
    runtimes = Runtimes(settings, http, system, platform="darwin")
    return Deps(
        settings=settings,
        http=core_http,
        core=core_client,
        catalog=fake_catalog,
        mcp=fake_mcp,
        # Short, so the test of a stalled Hugging Face does not wait the real 8 s.
        local_models=LocalModels(settings, http, core_client, runtimes, size_timeout_s=0.3),
        runtimes=runtimes,
    )
