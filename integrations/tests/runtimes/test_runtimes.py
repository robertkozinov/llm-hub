from pathlib import Path

import anyio
import pytest

from llmhub_integrations.errors import ApiError
from llmhub_integrations.runtimes.service import Runtimes
from llmhub_integrations.settings import Settings
from tests.fakes.mock_http import MockHttpFactory
from tests.runtimes.fake_releases import ASSET_HOST, FakeReleases
from tests.runtimes.fake_system import FakeSystem

APP = Path("/Applications/Ollama.app")
BREW_OLLAMA = Path("/opt/homebrew/bin/ollama")
# Stands for data_dir/runtimes/ollama/ollama: the data dir is the test's tmp_path.
INSTALLED = "<installed>"


@pytest.mark.parametrize(
    ("ollama_running", "apps", "commands", "expected"),
    [
        (True, {"Ollama": APP}, {"ollama": BREW_OLLAMA}, []),
        (False, {"Ollama": APP}, {"ollama": BREW_OLLAMA}, [("open_app", APP)]),
        (False, {}, {"ollama": BREW_OLLAMA}, [("spawn", str(BREW_OLLAMA), "serve")]),
        (False, {}, {}, [("spawn", INSTALLED, "serve")]),
    ],
    ids=["port_answers", "app_installed", "binary_in_path", "nothing_installed"],
)
async def test_ensure_ollama(
    runtimes: Runtimes,
    system: FakeSystem,
    settings: Settings,
    ollama_running: bool,
    apps: dict[str, Path],
    commands: dict[str, Path],
    expected: list[tuple[object, ...]],
) -> None:
    system.ollama_running = ollama_running
    system.apps = apps
    system.commands = commands
    installed = settings.data_dir / "runtimes" / "ollama" / "ollama"

    url = await runtimes.ensure_ollama()

    assert url == settings.ollama_url
    assert system.actions == [
        tuple(str(installed) if part == INSTALLED else part for part in action)
        for action in expected
    ]


async def test_started_ollama_gets_no_service_password(
    runtimes: Runtimes, system: FakeSystem, settings: Settings
) -> None:
    system.commands = {"ollama": BREW_OLLAMA}

    await runtimes.ensure_ollama()

    assert system.spawned_env == {"PATH": "/usr/bin", "OLLAMA_HOST": "127.0.0.1:11434"}


async def test_ensure_ollama_reuses_installed_build(
    runtimes: Runtimes, system: FakeSystem, releases: FakeReleases
) -> None:
    await runtimes.ensure_ollama()
    system.ollama_running = False  # Ollama quit; the service starts it again

    await runtimes.ensure_ollama()

    assert releases.requested.count(f"{ASSET_HOST}/ollama-darwin.tgz") == 1
    assert [a[0] for a in system.actions] == ["spawn", "spawn"]


async def test_ensure_ollama_concurrent_single_install(
    runtimes: Runtimes, system: FakeSystem, releases: FakeReleases, settings: Settings
) -> None:
    urls: list[str] = []

    async def ensure() -> None:
        urls.append(await runtimes.ensure_ollama())

    async with anyio.create_task_group() as tg:
        for _ in range(3):
            tg.start_soon(ensure)

    assert urls == [settings.ollama_url] * 3
    assert releases.requested.count(f"{ASSET_HOST}/ollama-darwin.tgz") == 1
    assert len(system.actions) == 1


async def test_ensure_ollama_fails_when_it_does_not_start(
    runtimes: Runtimes, system: FakeSystem
) -> None:
    system.commands = {"ollama": BREW_OLLAMA}
    system.starts = False

    with pytest.raises(ApiError) as e:
        await runtimes.ensure_ollama()

    assert e.value.status == 502
    assert e.value.code == "runtime_unavailable"


@pytest.mark.parametrize("runtime", ["ollama", "node"])
async def test_download_checksum_mismatch_fails(
    runtimes: Runtimes,
    system: FakeSystem,
    releases: FakeReleases,
    settings: Settings,
    runtime: str,
) -> None:
    releases.corrupt = True

    ensure = runtimes.ensure_ollama if runtime == "ollama" else runtimes.ensure_node

    with pytest.raises(ApiError) as e:
        await ensure()

    assert e.value.code == "runtime_unavailable"
    assert "checksum" in e.value.message
    assert system.actions == []
    assert not (settings.data_dir / "runtimes" / runtime).exists()


async def test_download_redirected_to_http_fails(
    runtimes: Runtimes, system: FakeSystem, releases: FakeReleases
) -> None:
    releases.asset_host = "http://release-assets.githubusercontent.test"

    with pytest.raises(ApiError) as e:
        await runtimes.ensure_ollama()

    assert e.value.code == "runtime_unavailable"
    assert system.actions == []


async def test_install_removes_leftovers_of_interrupted_installs(
    runtimes: Runtimes, settings: Settings
) -> None:
    leftover = settings.data_dir / "runtimes" / ".ollama-interrupted"
    (leftover / "unpacked").mkdir(parents=True)

    await runtimes.ensure_ollama()

    assert not leftover.exists()
    assert (settings.data_dir / "runtimes" / "ollama" / "ollama").is_file()


async def test_ensure_node_uses_npx_from_path(runtimes: Runtimes, system: FakeSystem) -> None:
    system.commands = {"npx": Path("/opt/homebrew/bin/npx")}

    assert await runtimes.ensure_node() == Path("/opt/homebrew/bin")


async def test_ensure_node_installs_lts(
    runtimes: Runtimes, releases: FakeReleases, settings: Settings
) -> None:
    node_bin = await runtimes.ensure_node()

    assert node_bin == settings.data_dir / "runtimes" / "node" / "bin"
    assert (node_bin / "npx").is_file()
    assert (node_bin / "node").is_file()
    # A second call finds the installed one.
    assert await runtimes.ensure_node() == node_bin
    assert sum(url.endswith(".tar.gz") for url in releases.requested) == 1


@pytest.mark.parametrize(
    ("commands", "environ", "expected"),
    [
        ({"uvx": Path("/usr/local/bin/uvx")}, {}, Path("/usr/local/bin/uvx")),
        # `uv run` puts the path of uv into UV; uvx is shipped next to it.
        ({}, {"UV": "/Users/me/.local/bin/uv"}, Path("/Users/me/.local/bin/uvx")),
    ],
    ids=["in_path", "next_to_uv"],
)
async def test_uvx_path(
    settings: Settings,
    system: FakeSystem,
    mock_http: MockHttpFactory,
    releases: FakeReleases,
    commands: dict[str, Path],
    environ: dict[str, str],
    expected: Path,
) -> None:
    system.commands = commands
    runtimes = Runtimes(settings, mock_http(releases.handle), system, environ=environ)

    assert runtimes.uvx_path() == expected


async def test_uvx_path_missing(
    settings: Settings, system: FakeSystem, mock_http: MockHttpFactory, releases: FakeReleases
) -> None:
    runtimes = Runtimes(settings, mock_http(releases.handle), system, environ={})

    with pytest.raises(ApiError) as e:
        runtimes.uvx_path()

    assert e.value.code == "runtime_unavailable"
