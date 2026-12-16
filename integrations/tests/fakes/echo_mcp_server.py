"""A real stdio MCP server for tests: run as `python echo_mcp_server.py [mode]`.

Tools: echo(text) returns the text; fail() is a tool error (is_error: true);
add_tool() adds the tool `extra` and sends notifications/tools/list_changed twice:
on the session for the initialize handshake and through subscriptions/listen for the
2026 protocol. A client may see both, so a test looks at the last PUT .../tools the
service sent, not at their number.
Modes: --hang-on-init never answers initialize; --crash-with-env prints the whole
environment to stderr and exits with code 1, as a server that dumps its config would.
"""

import os
import sys
import time

from mcp.server.mcpserver import Context, MCPServer
from mcp.server.mcpserver.exceptions import ToolError


def build_server() -> MCPServer:
    server = MCPServer("echo")

    @server.tool()
    def echo(text: str) -> str:
        return text

    @server.tool()
    def fail() -> str:
        raise ToolError("the tool failed on purpose")

    def extra() -> str:
        return "extra"

    @server.tool()
    async def add_tool(ctx: Context) -> str:
        server.add_tool(extra)
        # A client on the initialize handshake gets the notification on the session;
        # one on the 2026 protocol gets it through subscriptions/listen.
        await ctx.session.send_tool_list_changed()
        await ctx.notify_tools_changed()
        return "added extra"

    return server


def main(argv: list[str]) -> None:
    if "--crash-with-env" in argv:
        for name, value in os.environ.items():
            print(f"{name}={value}", file=sys.stderr)
        sys.exit(1)
    if "--hang-on-init" in argv:
        while True:
            time.sleep(3600)
    build_server().run("stdio")


if __name__ == "__main__":
    main(sys.argv[1:])
