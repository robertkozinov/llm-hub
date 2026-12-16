"""The test MCP server itself works, so a failing MCP test points at the service.

Real MCP servers from npm and PyPI speak the initialize handshake, so the client here
uses mode="legacy"; the server answers the 2026 protocol too.
"""

import subprocess
import sys

import anyio
import mcp_types
import pytest
from mcp import Client, StdioServerParameters

from tests.fakes import echo_mcp_server


def params(*args: str, env: dict[str, str] | None = None) -> StdioServerParameters:
    return StdioServerParameters(
        command=sys.executable, args=[echo_mcp_server.__file__, *args], env=env
    )


def text_of(result: mcp_types.CallToolResult) -> str:
    content = result.content[0]
    assert isinstance(content, mcp_types.TextContent)
    return content.text


@pytest.mark.parametrize("mode", ["legacy", "auto"])
async def test_tools(mode: str) -> None:
    async with Client(params(), mode=mode) as client:
        tools = await client.list_tools()
        echoed = await client.call_tool("echo", {"text": "hello"})
        failed = await client.call_tool("fail", {})

    assert {t.name for t in tools.tools} == {"echo", "fail", "add_tool"}
    assert (text_of(echoed), echoed.is_error) == ("hello", False)
    assert failed.is_error


async def test_add_tool_notifies_list_changed() -> None:
    changed = anyio.Event()

    async def on_message(message: object) -> None:
        if isinstance(message, mcp_types.ToolListChangedNotification):
            changed.set()

    async with Client(params(), mode="legacy", message_handler=on_message) as client:
        await client.call_tool("add_tool", {})
        with anyio.fail_after(5):
            await changed.wait()
        tools = await client.list_tools()

    assert "extra" in {t.name for t in tools.tools}


async def test_hang_on_init_never_answers() -> None:
    with anyio.move_on_after(1) as waiting:
        async with Client(params("--hang-on-init"), mode="legacy"):
            pass

    assert waiting.cancelled_caught


def test_crash_with_env_prints_env_and_exits_1() -> None:
    done = subprocess.run(
        [sys.executable, echo_mcp_server.__file__, "--crash-with-env"],
        env={"TOKEN": "s3cr3t-value"},
        capture_output=True,
        text=True,
        timeout=20,
        check=False,
    )

    assert done.returncode == 1
    assert "s3cr3t-value" in done.stderr
