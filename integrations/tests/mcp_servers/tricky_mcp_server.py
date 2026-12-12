"""The echo MCP server plus misbehaviours the manager has to survive.

Run as `python tricky_mcp_server.py [mode]`. Tools: those of echo_mcp_server and
hang(), which never returns.
Modes: --stubborn ignores SIGTERM and keeps running after its stdin closes, so only
SIGKILL stops it; --leak-in-chunks prints $TOKEN to stderr in parts with flushes in
between, inside a line longer than the service's line limit, then exits with code 1.
"""

import importlib.util
import os
import signal
import sys
import time
from pathlib import Path

import anyio
from mcp.server.mcpserver import MCPServer


def _echo_server() -> MCPServer:
    # Loaded by path: run as a script, this file does not have the tests package on sys.path.
    path = Path(__file__).parents[1] / "fakes" / "echo_mcp_server.py"
    spec = importlib.util.spec_from_file_location("echo_mcp_server", path)
    assert spec is not None
    assert spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    server: MCPServer = module.build_server()
    return server


def build_server() -> MCPServer:
    server = _echo_server()

    @server.tool()
    async def hang() -> str:
        await anyio.sleep_forever()
        return "never"

    return server


def leak_in_chunks() -> None:
    secret = os.environ["TOKEN"]
    half = len(secret) // 2
    for part in ("x" * 9000 + "TOKEN=" + secret[:half], secret[half:] + "\n"):
        sys.stderr.write(part)
        sys.stderr.flush()
        time.sleep(0.2)
    sys.exit(1)


def main(argv: list[str]) -> None:
    if "--leak-in-chunks" in argv:
        leak_in_chunks()
    if "--stubborn" in argv:
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
    build_server().run("stdio")
    if "--stubborn" in argv:
        while True:
            time.sleep(3600)


if __name__ == "__main__":
    main(sys.argv[1:])
