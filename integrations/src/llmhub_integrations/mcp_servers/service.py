import asyncio
import logging
import os
import re
import shlex
from collections import defaultdict
from collections.abc import Mapping
from pathlib import Path

import anyio
from mcp import MCPError

from llmhub_integrations.child_env import child_env
from llmhub_integrations.core_client import CoreClient, CoreError, ServerStatus
from llmhub_integrations.errors import ApiError
from llmhub_integrations.mcp_servers.process import ServerProcess, StopTimings
from llmhub_integrations.mcp_servers.redact import Redactor
from llmhub_integrations.mcp_servers.session import McpSession, StartError
from llmhub_integrations.models import ServerConfig, ToolCallRequest, ToolCallResult, ToolInfo
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings

log = logging.getLogger(__name__)

# A report sent while the caller is already cancelled waits no longer than this.
_LAST_REPORT_S = 2.0
_UNSAFE_IN_FILE_NAME = re.compile(r"[^A-Za-z0-9-]")


class McpManager:
    def __init__(
        self,
        settings: Settings,
        core: CoreClient,
        runtimes: RuntimesPort,
        *,
        base_env: Mapping[str, str] | None = None,
        # For the whole tool call: waiting for a connect or call that holds the server,
        # starting it, and the call itself. Under the core's 2-minute timeout for
        # tools/call (the stop of a server started for it comes on top, up to ~4.5 s),
        # so the service answers with its own error first.
        tool_call_timeout_s: float = 110,
        stop_timings: StopTimings | None = None,
    ) -> None:
        self._settings = settings
        self._core = core
        self._runtimes = runtimes
        self._base_env = dict(os.environ if base_env is None else base_env)
        self._tool_call_timeout_s = tool_call_timeout_s
        self._stop_timings = stop_timings or StopTimings()
        self._sessions: dict[str, McpSession] = {}
        # A connect and a call to one server must not start it twice.
        self._locks: defaultdict[str, asyncio.Lock] = defaultdict(asyncio.Lock)
        self._closing = False

    async def connect(self, name: str, cfg: ServerConfig) -> list[ToolInfo]:
        """Start the server, restarting it if it runs, within connect_timeout_s."""
        async with self._locks[name]:
            return (await self._restart(name, cfg)).tools

    async def stop(self, name: str) -> None:
        async with self._locks[name]:
            session = self._sessions.pop(name, None)
            if session is not None:
                await session.stop()

    async def call(self, req: ToolCallRequest) -> ToolCallResult:
        """Start the server first if it does not run; a tool's own error is is_error."""
        name = req.server
        cfg = ServerConfig(transport=req.transport, command_or_url=req.command_or_url, env=req.env)
        try:
            with anyio.fail_after(self._tool_call_timeout_s):
                session = await self._running_session(name, cfg)
                return await self._call_tool(name, session, req)
        except TimeoutError:
            raise ApiError(
                504,
                f"MCP server {name} did not answer {req.tool} within "
                f"{self._tool_call_timeout_s:g} s",
                code="mcp_call_timeout",
            ) from None

    async def _running_session(self, name: str, cfg: ServerConfig) -> McpSession:
        async with self._locks[name]:
            session = self._sessions.get(name)
            # The core sends the config with every call: a changed one means a restart.
            if session is not None and session.running and session.cfg == cfg:
                return session
            session = await self._restart(name, cfg)
            # The core may hold this server as stopped or failed, with the tools of its
            # last run: a connect would tell it both, so a start here does too.
            await self._report(name, "running", None)
            await self._push_tools(name, session.tools)
            return session

    async def _call_tool(
        self, name: str, session: McpSession, req: ToolCallRequest
    ) -> ToolCallResult:
        if req.tool not in {tool.name for tool in session.tools}:
            raise ApiError(
                404, f"MCP server {name} has no tool {req.tool}", code="mcp_tool_not_found"
            )
        try:
            return await session.call(req.tool, req.arguments)
        except MCPError as e:
            # The server answered with an error: it runs, the call was wrong.
            raise _call_failed(name, session.redact(str(e))) from None
        except Exception as e:
            # The connection broke (an HTTP server went away, the process is dying): a
            # next call has to connect anew rather than reuse it.
            reason = session.redact(str(e) or type(e).__name__)
            await self._drop(name, session, reason)
            raise _call_failed(name, reason) from None

    async def aclose(self) -> None:
        self._closing = True
        sessions, self._sessions = list(self._sessions.values()), {}
        async with anyio.create_task_group() as tg:
            for session in sessions:
                tg.start_soon(session.stop)

    async def _drop(self, name: str, session: McpSession, reason: str) -> None:
        async with self._locks[name]:
            if self._sessions.get(name) is not session:
                return  # already replaced by a connect or another call
            del self._sessions[name]
            await session.stop()
        await self._report(name, "error", f"MCP server {name} stopped: {reason}")

    async def _restart(self, name: str, cfg: ServerConfig) -> McpSession:
        # One deadline for all of it: stopping the old server and installing Node.js
        # count against the core's patience as much as initialize does. A caller with a
        # deadline of its own (a tool call) may cut it shorter.
        session: McpSession | None = None
        try:
            with anyio.move_on_after(self._settings.connect_timeout_s) as deadline:
                old = self._sessions.pop(name, None)
                if old is not None:
                    await old.stop()
                session = await self._new_session(name, cfg)
                await session.start()
                return session
        except StartError as e:
            self._forget(name, session)
            message = f"MCP server {name} did not start: {e}"
            await self._report(name, "error", message)
            raise ApiError(502, message, code="mcp_server_start_failed") from None
        except ApiError as e:
            # The command could not be prepared (broken, no Node.js): no process yet.
            await self._report(name, "error", e.message)
            raise
        except anyio.get_cancelled_exc_class():
            # The caller's deadline ran out or it went away: the process started for it
            # must not stay, and the core must not take the server for running.
            self._forget(name, session)
            with anyio.CancelScope(shield=True):
                if session is not None:
                    await session.stop()
                with anyio.move_on_after(_LAST_REPORT_S):
                    message = f"MCP server {name} did not start: the request for it gave up"
                    await self._report(name, "error", message)
            raise
        assert deadline.cancelled_caught
        self._forget(name, session)
        if session is not None:
            await session.stop()
        message = f"MCP server {name} did not start within {self._settings.connect_timeout_s:g} s"
        await self._report(name, "error", message)
        raise ApiError(504, message, code="mcp_connect_timeout")

    async def _new_session(self, name: str, cfg: ServerConfig) -> McpSession:
        redact = Redactor([*cfg.env.values(), self._settings.core_token])
        process = await self._process_of(name, cfg, redact) if cfg.transport == "stdio" else None
        # Checked after the awaits above: aclose may have run meanwhile, and a session
        # added after it would outlive the service.
        if self._closing:
            raise ApiError(503, "the integrations service is stopping", code="service_stopping")
        session: McpSession

        async def died(reason: str) -> None:
            # A late report of a replaced session must not overwrite the new one's status.
            if self._sessions.get(name) is session:
                await self._report(name, "error", f"MCP server {name} stopped: {reason}")

        session = McpSession(
            cfg,
            redact,
            process,
            on_tools_changed=lambda tools: self._push_tools(name, tools),
            on_died=died,
        )
        self._sessions[name] = session
        return session

    def _forget(self, name: str, session: McpSession | None) -> None:
        if session is not None and self._sessions.get(name) is session:
            del self._sessions[name]

    async def _process_of(self, name: str, cfg: ServerConfig, redact: Redactor) -> ServerProcess:
        try:
            argv = shlex.split(cfg.command_or_url)
        except ValueError as e:
            raise ApiError(
                502, f"MCP server {name} has a broken command: {e}", code="mcp_server_start_failed"
            ) from None
        if not argv:
            raise ApiError(502, f"MCP server {name} has no command", code="mcp_server_start_failed")
        env = child_env(self._base_env)
        # npx and uvx come from the service's own runtimes: the user may have neither.
        if argv[0] == "npx":
            node_dir = await self._ensure_node(name, redact)
            argv[0] = str(node_dir / "npx")
            # npx runs node by name, so node has to be on PATH as well.
            env["PATH"] = os.pathsep.join(p for p in (str(node_dir), env.get("PATH")) if p)
        elif argv[0] == "uvx":
            argv[0] = str(self._runtimes.uvx_path())
        env |= cfg.env
        log_path = self._log_dir / f"{_UNSAFE_IN_FILE_NAME.sub('_', name)}.log"
        return ServerProcess(argv, env, log_path, redact, self._stop_timings)

    async def _ensure_node(self, name: str, redact: Redactor) -> Path:
        try:
            return await self._runtimes.ensure_node()
        except ApiError:
            raise
        except Exception as e:
            raise ApiError(
                502,
                f"MCP server {name} needs Node.js, which is not available: "
                f"{redact(str(e) or type(e).__name__)}",
                code="mcp_server_start_failed",
            ) from None

    @property
    def _log_dir(self) -> Path:
        return self._settings.data_dir / "mcp-logs"

    async def _push_tools(self, name: str, tools: list[ToolInfo]) -> None:
        try:
            await self._core.put_tools(name, tools)
        except CoreError as e:
            _log_core_error("tools of", name, e)

    async def _report(self, name: str, status: ServerStatus, last_error: str | None) -> None:
        # On shutdown the servers end because the service does, not by failing.
        if self._closing:
            return
        try:
            await self._core.patch_server(name, status, last_error)
        except CoreError as e:
            _log_core_error("status of", name, e)


def _call_failed(name: str, reason: str) -> ApiError:
    return ApiError(502, f"MCP server {name} failed the call: {reason}", code="mcp_call_failed")


# A 404 is the user having deleted the server meanwhile; anything else, a core that is
# down or restarting. Neither is a reason to stop serving.
def _log_core_error(what: str, name: str, e: CoreError) -> None:
    log.warning("could not send the %s MCP server %s to the core: %s", what, name, e)
