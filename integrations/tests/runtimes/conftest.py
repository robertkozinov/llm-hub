import pytest

from llmhub_integrations.runtimes.service import Runtimes
from llmhub_integrations.settings import Settings
from tests.fakes.mock_http import MockHttpFactory
from tests.runtimes.fake_releases import FakeReleases
from tests.runtimes.fake_system import FakeSystem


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
        environ={"PATH": "/usr/bin"},
        start_timeout_s=0.5,
    )
