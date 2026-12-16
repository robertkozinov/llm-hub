"""A stdio MCP server process, as a transport for `mcp.Client`.

Not the SDK's `stdio_client`: that one starts the server in a new session, out of the
service's process group, so `llmhub serve` stopping the group would leave it running;
and it hands stderr to a file as is, while stderr may hold the server's env.
"""

import logging
import os
import signal
from collections import deque
from collections.abc import AsyncIterator, Mapping, Sequence
from contextlib import asynccontextmanager, suppress
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path

import anyio
import mcp_types
from anyio.abc import ByteReceiveStream, Process
from anyio.streams.text import TextReceiveStream
from mcp.client._transport import TransportStreams
from mcp.shared.message import SessionMessage

from llmhub_integrations.mcp_servers.redact import Redactor

log = logging.getLogger(__name__)

_EXIT_POLL_S = 0.02
# Waits on the way out after the process is signalled: for its stderr to be read to the
# end, and for the pipes to close.
_EXITED_WAIT_S = 1.0

# The stderr lines kept for the reason of a failure: a crashing server says why there.
TAIL_LINES = 20
TAIL_CHARS = 1000
# A line longer than this goes to the log in parts, so a server cannot grow memory
# without bound by never printing a newline.
MAX_LINE_CHARS = 8192
# On start, a log bigger than this moves to <name>.log.1 (one generation kept), so a
# chatty server does not fill the disk over months of restarts.
LOG_ROTATE_BYTES = 5 * 1024 * 1024


@dataclass(frozen=True)
class StopTimings:
    """How long each step of stopping waits before the next, harder one.

    A server that reads its stdin exits on EOF; others need signals. The worst case, a
    server that ignores EOF and SIGTERM, takes the three, then _EXITED_WAIT_S for its
    stderr and sigkill_reap_s again for the pipes: ~4.5 s with the defaults. On `serve`
    stopping that may outlast the core's patience (SIGKILL 5 s after SIGTERM), which is
    harmless: the core signals the whole process group, which the servers are in, so they
    get the same SIGTERM and then the same SIGKILL as the service.
    """

    stdin_eof_grace_s: float = 0.5
    sigterm_grace_s: float = 2.0
    sigkill_reap_s: float = 0.5


class ServerProcess:
    def __init__(
        self,
        argv: Sequence[str],
        env: Mapping[str, str],
        log_path: Path,
        redact: Redactor,
        stop_timings: StopTimings = StopTimings(),
    ) -> None:
        self._argv = list(argv)
        self._stop_timings = stop_timings
        self._env = dict(env)
        self._log_path = log_path
        self._redact = redact
        self._tail: deque[str] = deque(maxlen=TAIL_LINES)
        self._returncode: int | None = None
        # Set once the process is gone and its stderr is read to the end.
        self.exited = anyio.Event()

    def exit_reason(self) -> str:
        code = self._returncode
        if code is None:
            reason = "the process stopped answering"
        elif code < 0:
            reason = f"the process was killed by signal {-code}"
        else:
            reason = f"the process exited with code {code}"
        # Whole lines only: a cut inside a line could leave the start of a value that
        # the mask no longer recognises. Masked once more after joining, to be sure.
        lines: list[str] = []
        size = 0
        for line in reversed(self._tail):
            size += len(line) + 1
            if size > TAIL_CHARS:
                break
            lines.insert(0, line)
        tail = self._redact("\n".join(lines))
        return f"{reason}: {tail}" if tail else reason

    @asynccontextmanager
    async def transport(self) -> AsyncIterator[TransportStreams]:
        await _rotate(anyio.Path(self._log_path))
        process = await anyio.open_process(self._argv, env=self._env)
        read_writer, read_stream = anyio.create_memory_object_stream[SessionMessage | Exception](0)
        write_stream, write_reader = anyio.create_memory_object_stream[SessionMessage](0)
        stderr_done = anyio.Event()

        async def read_stdout() -> None:
            assert process.stdout is not None
            async with read_writer:
                buffer = ""
                with suppress(anyio.ClosedResourceError, anyio.BrokenResourceError):
                    async for chunk in TextReceiveStream(process.stdout, errors="replace"):
                        *lines, buffer = (buffer + chunk).split("\n")
                        for line in lines:
                            if line.strip():
                                await read_writer.send(_parse(line))

        async def write_stdin() -> None:
            assert process.stdin is not None
            try:
                async with write_reader:
                    async for message in write_reader:
                        data = message.message.model_dump_json(by_alias=True, exclude_unset=True)
                        await process.stdin.send((data + "\n").encode())
            except (anyio.ClosedResourceError, anyio.BrokenResourceError, OSError):
                # The server is gone: end the session's reads instead of leaving a request hanging.
                await read_writer.aclose()

        async def read_stderr() -> None:
            assert process.stderr is not None
            try:
                await self._log_stderr(process.stderr)
            finally:
                stderr_done.set()

        async def watch_exit() -> None:
            await _wait_exit(process)
            self._returncode = process.returncode
            with anyio.move_on_after(_EXITED_WAIT_S):
                await stderr_done.wait()
            self.exited.set()

        async with anyio.create_task_group() as tg:
            tg.start_soon(read_stdout)
            tg.start_soon(write_stdin)
            tg.start_soon(read_stderr)
            tg.start_soon(watch_exit)
            try:
                yield read_stream, write_stream
            finally:
                # Shielded and bounded: a cancelled caller must still not leave the process.
                with anyio.CancelScope(shield=True):
                    write_stream.close()
                    read_stream.close()
                    await _stop(process, self._stop_timings)
                    # Not self.exited: a caller's cancel reaches watch_exit too, and it
                    # would never set it. The stderr reader ends either way.
                    with anyio.move_on_after(_EXITED_WAIT_S):
                        await stderr_done.wait()
                    self._returncode = process.returncode
                    self.exited.set()
                    with anyio.move_on_after(self._stop_timings.sigkill_reap_s):
                        await process.aclose()
                tg.cancel_scope.cancel()

    async def _log_stderr(self, stderr: ByteReceiveStream) -> None:
        async with await anyio.open_file(self._log_path, "a", encoding="utf-8") as f:
            started = datetime.now(UTC).isoformat(timespec="seconds")
            await f.write(f"--- started {started}\n")
            buffer = ""

            async def emit(text: str) -> None:
                await f.write(text + "\n")
                await f.flush()
                self._tail.append(text)

            with suppress(anyio.ClosedResourceError, anyio.BrokenResourceError):
                async for chunk in TextReceiveStream(stderr, errors="replace"):
                    *lines, buffer = (buffer + chunk).split("\n")
                    for line in lines:
                        await emit(self._redact(line))
                    if len(buffer) > MAX_LINE_CHARS:
                        # Masked before the cut; the last chars stay, as they may start a
                        # secret whose end has not come yet.
                        masked = self._redact(buffer)
                        cut = max(len(masked) - max(self._redact.longest - 1, 0), 0)
                        await emit(masked[:cut])
                        buffer = masked[cut:]
            if buffer:
                await emit(self._redact(buffer))


async def _rotate(log: anyio.Path) -> None:
    await log.parent.mkdir(parents=True, exist_ok=True)
    with suppress(FileNotFoundError):
        if (await log.stat()).st_size > LOG_ROTATE_BYTES:
            await log.replace(log.with_name(log.name + ".1"))


def _parse(line: str) -> SessionMessage | Exception:
    try:
        return SessionMessage(mcp_types.jsonrpc_message_adapter.validate_json(line, by_name=False))
    except ValueError as e:
        # The session hands it to the message handler; the line itself may be anything.
        return ValueError(f"the MCP server wrote a line that is not JSON-RPC: {type(e).__name__}")


async def _stop(process: Process, timings: StopTimings) -> None:
    """Close stdin, then SIGTERM, then SIGKILL to the process and its descendants.

    Not to the process group: that is the service's own. Descendants are found up front,
    by parent pid, because a launcher (npx, a shell script) that dies first leaves its
    server an orphan nobody would stop.
    """
    tree = await _descendants(process.pid)
    if process.stdin is not None:
        with suppress(OSError, anyio.BrokenResourceError, anyio.ClosedResourceError):
            await process.stdin.aclose()
    for sig, wait_s in (
        (None, timings.stdin_eof_grace_s),
        (signal.SIGTERM, timings.sigterm_grace_s),
        (signal.SIGKILL, timings.sigkill_reap_s),
    ):
        if sig is not None:
            for pid in [process.pid, *tree] if process.returncode is None else tree:
                with suppress(ProcessLookupError, PermissionError):
                    os.kill(pid, sig)
        if await _gone_within(process, tree, wait_s):
            return
    log.warning("MCP server process %d or its children are alive after SIGKILL", process.pid)


async def _descendants(pid: int) -> list[int]:
    try:
        ps = await anyio.run_process(["ps", "-A", "-o", "pid=,ppid="], check=False)
    except OSError:
        return []
    children: dict[int, list[int]] = {}
    for line in ps.stdout.decode(errors="replace").splitlines():
        fields = line.split()
        if len(fields) == 2 and fields[0].isdigit() and fields[1].isdigit():
            children.setdefault(int(fields[1]), []).append(int(fields[0]))
    found: list[int] = []
    queue = [pid]
    while queue:
        for child in children.get(queue.pop(), []):
            found.append(child)
            queue.append(child)
    return found


def _alive(pid: int) -> bool:
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return False  # the pid went to another user's process: ours is gone
    return True


async def _gone_within(process: Process, tree: list[int], wait_s: float) -> bool:
    with anyio.move_on_after(wait_s):
        await _wait_exit(process)
        while any(_alive(pid) for pid in tree):  # noqa: ASYNC110
            await anyio.sleep(_EXIT_POLL_S)
    return process.returncode is not None and not any(_alive(pid) for pid in tree)


async def _wait_exit(process: Process) -> None:
    # Not process.wait(): it also waits for the pipes to close, which a child of the
    # server that inherited them can hold open. Nothing signals the exit alone.
    while process.returncode is None:  # noqa: ASYNC110
        await anyio.sleep(_EXIT_POLL_S)
