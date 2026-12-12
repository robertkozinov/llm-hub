import dataclasses
import time
from collections.abc import Callable

import anyio
import httpx
import uvicorn

from llmhub_integrations.app import Deps, create_app
from llmhub_integrations.main import server_config
from tests.fakes.fake_services import Calls, FakeMcp

CONFIG = {"transport": "stdio", "command_or_url": "slow", "env": {}}


# uvicorn.Server has no event for "started", and the fakes record calls in a list.
async def until(condition: Callable[[], bool]) -> None:
    for _ in range(1000):
        if condition():
            return
        await anyio.sleep(0.01)
    raise TimeoutError


# The core sends SIGKILL 5 s after SIGTERM: a connect still running must not hold
# the shutdown, or the MCP processes are never stopped.
async def test_shutdown_does_not_wait_for_long_requests(
    deps: Deps, fake_mcp: FakeMcp, service_calls: Calls
) -> None:
    fake_mcp.hold = anyio.Event()
    deps = dataclasses.replace(deps, settings=dataclasses.replace(deps.settings, port=0))
    server = uvicorn.Server(server_config(create_app(deps), deps.settings))

    async def connect(port: int) -> None:
        headers = {"Authorization": f"Bearer {deps.settings.core_token}"}
        async with httpx.AsyncClient(headers=headers, timeout=30) as client:
            await client.post(f"http://127.0.0.1:{port}/mcp/servers/s/connect", json=CONFIG)

    with anyio.fail_after(10):
        async with anyio.create_task_group() as tg:
            tg.start_soon(server.serve)
            await until(lambda: server.started)
            port = server.servers[0].sockets[0].getsockname()[1]
            tg.start_soon(connect, port)
            await until(lambda: bool(service_calls))

            stopping = time.monotonic()
            server.should_exit = True
            await until(lambda: ("mcp.aclose",) in service_calls)
            took = time.monotonic() - stopping
            tg.cancel_scope.cancel()

    assert took < 4
