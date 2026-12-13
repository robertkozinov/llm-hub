import asyncio
import dataclasses
from collections.abc import AsyncIterator

import anyio
import pytest

from llmhub_integrations.app import Deps, create_app
from tests.waiting import wait_for

# The service outlived a core killed at once (the terminal tab closed) and kept the port,
# so the next `serve` could not start its own: it stops once the core is gone.


class Core:
    """A socket listening where the core would: counts connections, can be closed."""

    def __init__(self) -> None:
        self.connections = 0
        self.server: asyncio.Server | None = None

    async def _accept(self, _: asyncio.StreamReader, writer: asyncio.StreamWriter) -> None:
        self.connections += 1
        writer.close()

    async def start(self) -> int:
        self.server = await asyncio.start_server(self._accept, "127.0.0.1", 0)
        port: int = self.server.sockets[0].getsockname()[1]
        return port

    async def close(self) -> None:
        assert self.server is not None
        self.server.close()
        await self.server.wait_closed()


@pytest.fixture
async def core() -> AsyncIterator[Core]:
    core = Core()
    yield core
    if core.server is not None and core.server.is_serving():
        await core.close()


@pytest.fixture
def stopped() -> anyio.Event:
    return anyio.Event()


@pytest.fixture
async def watched_deps(deps: Deps, core: Core, stopped: anyio.Event) -> Deps:
    port = await core.start()
    settings = dataclasses.replace(
        deps.settings,
        core_url=f"http://127.0.0.1:{port}",
        core_watch_interval_s=0.01,
        core_watch_misses=3,
    )
    return dataclasses.replace(deps, settings=settings, stop=stopped.set)


async def test_stops_when_core_is_gone(
    watched_deps: Deps, core: Core, stopped: anyio.Event
) -> None:
    app = create_app(watched_deps)
    async with app.router.lifespan_context(app):
        await wait_for(lambda: core.connections >= 2)
        assert not stopped.is_set()

        await core.close()
        with anyio.fail_after(5):
            await stopped.wait()


async def test_keeps_running_while_core_listens(
    watched_deps: Deps, core: Core, stopped: anyio.Event
) -> None:
    app = create_app(watched_deps)
    async with app.router.lifespan_context(app):
        await wait_for(lambda: core.connections >= 10)

    assert not stopped.is_set()
