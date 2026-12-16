import pytest

from llmhub_integrations.runtimes.service import Runtimes
from llmhub_integrations.settings import Settings
from tests.fakes.mock_http import MockHttpFactory
from tests.runtimes.fake_releases import FakeReleases
from tests.runtimes.fake_system import FakeSystem

# The service's environment as `llmhub serve` gives it: with the core's address and password.
SERVICE_ENV = {
    "PATH": "/usr/bin",
    "LLMHUB_URL": "http://127.0.0.1:4000",
    "LLMHUB_TOKEN": "service-password",
}


@pytest.fixture
def system() -> FakeSystem:
    return FakeSystem()


@pytest.fixture
def releases() -> FakeReleases:
    return FakeReleases()


@pytest.fixture
def runtimes(
    settings: Settings, mock_http: MockHttpFactory, system: FakeSystem, releases: FakeReleases
) -> Runtimes:
    return Runtimes(
        settings,
        mock_http(releases.handle),
        system,
        platform="darwin",
        machine="arm64",
        environ=SERVICE_ENV,
        start_timeout_s=0.5,
    )
