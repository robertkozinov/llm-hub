import asyncio
import os
from collections.abc import AsyncIterator, Iterator, Mapping
from dataclasses import dataclass
from pathlib import Path

import httpx
import pytest
import uvicorn

from llmhub_integrations.app import Deps
from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.mcp_servers.process import StopTimings
from llmhub_integrations.mcp_servers.service import McpManager
from llmhub_integrations.settings import Settings
from tests.fakes import echo_mcp_server
from tests.fakes.fake_services import Calls, FakeCatalog, FakeLocalModels, FakeRuntimes
from tests.mcp_servers.processes import echo_command, server_pids, write_launcher


@pytest.fixture(autouse=True)
def no_servers_left() -> Iterator[None]:
    """Every test ends with its MCP processes gone: the service must not leak them."""
    yield
    assert server_pids() == set()


@pytest.fixture
def connect_timeout_s() -> float:
    return 30


@pytest.fixture
def tool_call_timeout_s() -> float:
    return 110


@pytest.fixture
def node_install_s() -> float:
    """How long installing Node.js takes; a test raises it to run out a deadline."""
    return 0


@pytest.fixture
def settings(tmp_path: Path, connect_timeout_s: float) -> Settings:
    return Settings(
        core_url="http://core.test",
        core_token="test-service-token",
        data_dir=tmp_path / "data",
        connect_timeout_s=connect_timeout_s,
    )


@pytest.fixture
def base_env(settings: Settings) -> Mapping[str, str]:
    """The service's own environment as `llmhub serve` gives it: with the service password."""
    return {**os.environ, "LLMHUB_URL": settings.core_url, "LLMHUB_TOKEN": settings.core_token}


@dataclass
class SlowRuntimes(FakeRuntimes):
    node_install_s: float = 0

    async def ensure_node(self) -> Path:
        await asyncio.sleep(self.node_install_s)
        return await super().ensure_node()


@pytest.fixture
def fake_runtimes(service_calls: Calls, tmp_path: Path, node_install_s: float) -> SlowRuntimes:
    runtimes = SlowRuntimes(
        service_calls,
        node_dir=tmp_path / "node" / "bin",
        uvx=tmp_path / "uv" / "uvx",
        node_install_s=node_install_s,
    )
    write_launcher(runtimes.node_dir / "npx", echo_command())
    write_launcher(runtimes.uvx, echo_command())
    return runtimes


@pytest.fixture
def manager(
    settings: Settings,
    core_client: CoreClient,
    fake_runtimes: FakeRuntimes,
    base_env: Mapping[str, str],
    tool_call_timeout_s: float,
) -> McpManager:
    return McpManager(
        settings,
        core_client,
        fake_runtimes,
        base_env=base_env,
        tool_call_timeout_s=tool_call_timeout_s,
        # Short, so the many stops in these tests do not add up; every step still runs.
        stop_timings=StopTimings(stdin_eof_grace_s=0.2, sigterm_grace_s=0.3, sigkill_reap_s=0.3),
    )


@pytest.fixture
def deps(
    settings: Settings,
    core_http: httpx.AsyncClient,
    core_client: CoreClient,
    fake_catalog: FakeCatalog,
    fake_local_models: FakeLocalModels,
    fake_runtimes: FakeRuntimes,
    manager: McpManager,
) -> Deps:
    return Deps(
        settings=settings,
        http=core_http,
        core=core_client,
        catalog=fake_catalog,
        mcp=manager,
        local_models=fake_local_models,
        runtimes=fake_runtimes,
    )


class HttpEcho:
    """The echo server over streamable HTTP on 127.0.0.1; it can go down and come back."""

    def __init__(self) -> None:
        self.port = 0
        self._server: uvicorn.Server | None = None
        self._task: asyncio.Task[None] | None = None

    @property
    def url(self) -> str:
        return f"http://127.0.0.1:{self.port}/mcp"

    async def start(self) -> None:
        app = echo_mcp_server.build_server().streamable_http_app()
        # The client holds a stream open; going down must not wait for it.
        config = uvicorn.Config(
            app, host="127.0.0.1", port=self.port, log_level="warning", timeout_graceful_shutdown=1
        )
        self._server = server = uvicorn.Server(config)
        self._task = task = asyncio.create_task(server.serve())
        while not server.started:
            if task.done():
                task.result()  # uvicorn could not start: fail with its error, not hang
            await asyncio.sleep(0.01)
        self.port = server.servers[0].sockets[0].getsockname()[1]

    async def stop(self) -> None:
        if self._server is not None and self._task is not None:
            self._server.should_exit = True
            await self._task
            self._server = self._task = None


@pytest.fixture
async def http_echo() -> AsyncIterator[HttpEcho]:
    server = HttpEcho()
    await server.start()
    yield server
    await server.stop()
