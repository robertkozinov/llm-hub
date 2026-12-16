"""Stopping the service once the core is gone.

The core starts the service as `sh -c` -> `uv run` -> python and stops it with SIGTERM to
the group. Killed at once (a terminal tab closed), the core sends nothing, and the
service would live on holding its port, so the next `serve` could not start its own.
The parent process does not tell: it is `uv`, which outlives the core too. So the
service checks the core's address: once nothing listens there, the core is gone. The
check is a bare TCP connect, not an HTTP request: the core logs every request.
"""

import logging
from collections.abc import Callable
from urllib.parse import urlsplit

import anyio

log = logging.getLogger(__name__)


async def watch_core(
    core_url: str,
    stop: Callable[[], None],
    interval_s: float,
    misses: int,
    connect_timeout_s: float = 1.0,
) -> None:
    """Call stop once connections to the core are refused `misses` times in a row."""
    url = urlsplit(core_url)
    host = url.hostname or "127.0.0.1"
    port = url.port or (443 if url.scheme == "https" else 80)
    missed = 0
    while missed < misses:
        await anyio.sleep(interval_s)
        missed = 0 if await _listens(host, port, connect_timeout_s) else missed + 1
    log.warning("the core refused %d connections in a row: it is gone, stopping", misses)
    stop()


# A timeout is a busy core, not a gone one: only a refused connection counts.
async def _listens(host: str, port: int, timeout_s: float) -> bool:
    try:
        with anyio.fail_after(timeout_s):
            stream = await anyio.connect_tcp(host, port)
    except TimeoutError:
        return True
    except OSError:
        return False
    await stream.aclose()
    return True
