"""One connection to one MCP server, from start to stop or death."""

import asyncio
import logging
from collections.abc import Awaitable, Callable
from contextlib import AbstractAsyncContextManager
from typing import Any

import anyio
import mcp_types
from mcp import Client
from mcp.client._transport import TransportStreams
from mcp.client.session import IncomingMessage

from llmhub_integrations.mcp_servers.process import ServerProcess
from llmhub_integrations.mcp_servers.redact import Redactor
from llmhub_integrations.models import ServerConfig, ToolCallResult, ToolInfo

log = logging.getLogger(__name__)

_MAX_TOOL_PAGES = 100

ToolsChanged = Callable[[list[ToolInfo]], Awaitable[None]]
Died = Callable[[str], Awaitable[None]]


class StartError(Exception):
    """The server did not come up; the message is already redacted."""


class McpSession:
    """Runs the server in its own task: the mcp Client must be entered and left in one task.

    `start` waits for initialize and tools/list (the caller bounds it); the task then lives
    until `stop` or until the process dies, which it reports through `on_died`.
    """

    def __init__(
        self,
        cfg: ServerConfig,
        redact: Redactor,
        process: ServerProcess | None,
        on_tools_changed: ToolsChanged,
        on_died: Died,
    ) -> None:
        self.cfg = cfg
        self.tools: list[ToolInfo] = []
        self._redact = redact
        self._process = process
        self._on_tools_changed = on_tools_changed
        self._on_died = on_died
        self._client: Client | None = None
        self._scope = anyio.CancelScope()
        self._ready = anyio.Event()
        self._settled = anyio.Event()  # ready, or the task is over
        self._done = anyio.Event()
        self._finished = anyio.Event()  # the death, if any, is reported
        self._list_changed = anyio.Event()
        self._failure: Exception | None = None
        self._stopping = False
        self._task: asyncio.Task[None] | None = None

    @property
    def running(self) -> bool:
        return self._ready.is_set() and not self._done.is_set()

    async def start(self) -> list[ToolInfo]:
        self._task = asyncio.create_task(self._run())
        await self._settled.wait()
        if not self._ready.is_set():
            raise StartError(self._failure_reason())
        return self.tools

    async def stop(self) -> None:
        self._stopping = True
        self._scope.cancel()
        # Waits out a death report in flight too, so it cannot land after whatever the
        # caller reports next.
        if self._task is not None:
            await self._finished.wait()

    async def call(self, tool: str, arguments: dict[str, Any]) -> ToolCallResult:
        assert self._client is not None
        result = await self._client.call_tool(tool, arguments)
        return ToolCallResult(
            content=[
                c.model_dump(mode="json", by_alias=True, exclude_none=True) for c in result.content
            ],
            is_error=result.is_error,
        )

    def redact(self, text: str) -> str:
        return self._redact(text)

    async def _run(self) -> None:
        try:
            with self._scope:
                async with anyio.create_task_group() as tg:
                    tg.start_soon(self._serve, tg.cancel_scope)
                    if self._process is not None:
                        await self._process.exited.wait()
                        tg.cancel_scope.cancel()
        except Exception as e:
            self._failure = self._failure or e
        finally:
            self._done.set()
            self._settled.set()
        try:
            if self._ready.is_set() and not self._stopping:
                await self._report_death()
        finally:
            self._finished.set()

    async def _serve(self, group: anyio.CancelScope) -> None:
        try:
            async with self._client_of() as client:
                self._client = client
                self.tools = await _list_tools(client)
                self._ready.set()
                self._settled.set()
                while True:
                    await self._list_changed.wait()
                    self._list_changed = anyio.Event()
                    await self._refresh_tools(client)
        except Exception as e:
            self._failure = e
            group.cancel()

    def _client_of(self) -> AbstractAsyncContextManager[Client]:
        server: AbstractAsyncContextManager[TransportStreams] | str = (
            self._process.transport() if self._process is not None else self.cfg.command_or_url
        )
        # legacy: the servers on npm and PyPI speak the initialize handshake. No cache:
        # tools/list must reach the server after it says the list changed.
        return Client(server, mode="legacy", cache=None, message_handler=self._on_message)

    async def _on_message(self, message: IncomingMessage) -> None:
        # Only a flag here: the handler runs on the session's receive path, a request
        # from it could wait on itself.
        if isinstance(message, mcp_types.ToolListChangedNotification):
            self._list_changed.set()

    async def _refresh_tools(self, client: Client) -> None:
        try:
            self.tools = await _list_tools(client)
        except Exception as e:
            log.warning("tools/list after list_changed failed: %s", self._redact(str(e)))
            return
        await self._on_tools_changed(self.tools)

    async def _report_death(self) -> None:
        if self._process is not None:
            with anyio.move_on_after(1):
                await self._process.exited.wait()
        try:
            await self._on_died(self._failure_reason())
        except Exception as e:
            # Nobody awaits this task: an escaping error would only be lost. The type
            # alone is logged, the text could quote the server's env.
            log.warning("reporting a dead MCP server failed: %s", type(e).__name__)

    def _failure_reason(self) -> str:
        if self._process is not None and self._process.exited.is_set():
            return self._redact(self._process.exit_reason())
        if self._failure is not None:
            return self._redact(_describe(self._failure))
        return "the connection ended"


async def _list_tools(client: Client) -> list[ToolInfo]:
    tools: list[ToolInfo] = []
    cursor: str | None = None
    for _ in range(_MAX_TOOL_PAGES):
        page = await client.list_tools(cursor=cursor)
        tools += [
            ToolInfo(name=t.name, description=t.description or "", input_schema=t.input_schema)
            for t in page.tools
        ]
        cursor = page.next_cursor
        if cursor is None:
            break
    return tools


def _describe(e: BaseException) -> str:
    if isinstance(e, BaseExceptionGroup) and len(e.exceptions) == 1:
        return _describe(e.exceptions[0])
    if isinstance(e, FileNotFoundError):
        return f"command not found: {e.filename}"
    return str(e) or type(e).__name__
