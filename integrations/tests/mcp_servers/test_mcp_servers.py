"""The MCP server manager behind the HTTP layer, on real echo server processes."""

import asyncio
import logging
import os
import signal
import time
from pathlib import Path
from typing import Any

import anyio
import httpx
import pytest

from llmhub_integrations.mcp_servers.service import McpManager
from llmhub_integrations.settings import Settings
from tests.fakes.fake_core import FakeCore
from tests.fakes.fake_services import FakeRuntimes
from tests.mcp_servers.conftest import HttpEcho
from tests.mcp_servers.processes import (
    echo_command,
    server_pids,
    tricky_command,
    write_launcher,
)
from tests.waiting import wait_for

SECRET = "s3cr3t-value"


def stdio(command: str, env: dict[str, str] | None = None) -> dict[str, Any]:
    return {"transport": "stdio", "command_or_url": command, "env": env or {}}


def tool_call(tool: str, arguments: dict[str, Any], cfg: dict[str, Any]) -> dict[str, Any]:
    return {"server": "echo", "tool": tool, "arguments": arguments, **cfg}


ECHO = stdio(echo_command())


async def connect(client: httpx.AsyncClient, cfg: dict[str, Any], name: str = "echo") -> Any:
    response = await client.post(f"/mcp/servers/{name}/connect", json=cfg)
    assert response.status_code == 200, response.text
    return response.json()


def core_calls(fake_core: FakeCore, method: str, path: str) -> list[dict[str, Any]]:
    return [body for m, p, body in fake_core.calls if (m, p) == (method, path)]


async def test_connect_returns_tools(app_client: httpx.AsyncClient) -> None:
    body = await connect(app_client, ECHO)

    tools = {tool["name"]: tool for tool in body["tools"]}
    assert set(tools) == {"echo", "fail", "add_tool"}
    assert "text" in tools["echo"]["input_schema"]["properties"]


@pytest.mark.parametrize("launcher", ["npx -y @acme/echo-mcp@1.0.0", "uvx acme-echo-mcp==1.0.0"])
async def test_connect_runs_npx_and_uvx_from_runtimes(
    app_client: httpx.AsyncClient, launcher: str
) -> None:
    body = await connect(app_client, stdio(launcher))

    assert {tool["name"] for tool in body["tools"]} == {"echo", "fail", "add_tool"}


async def test_call_echo(app_client: httpx.AsyncClient) -> None:
    await connect(app_client, ECHO)

    response = await app_client.post(
        "/mcp/tools/call", json=tool_call("echo", {"text": "hello"}, ECHO)
    )

    assert response.status_code == 200
    assert response.json() == {"content": [{"type": "text", "text": "hello"}], "is_error": False}


async def test_call_tool_error_is_200_with_is_error(app_client: httpx.AsyncClient) -> None:
    await connect(app_client, ECHO)

    response = await app_client.post("/mcp/tools/call", json=tool_call("fail", {}, ECHO))

    assert response.status_code == 200
    assert response.json()["is_error"] is True
    assert "failed on purpose" in response.json()["content"][0]["text"]


async def test_call_starts_server_if_needed(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    response = await app_client.post(
        "/mcp/tools/call", json=tool_call("echo", {"text": "cold"}, ECHO)
    )

    assert response.status_code == 200
    assert response.json()["content"][0]["text"] == "cold"
    assert len(server_pids()) == 1
    # The core may hold the server as stopped, with the tools of its last run.
    assert core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo") == [{"status": "running"}]
    [pushed] = core_calls(fake_core, "PUT", "/internal/mcp/servers/echo/tools")
    assert {tool["name"] for tool in pushed["tools"]} == {"echo", "fail", "add_tool"}


@pytest.mark.parametrize(
    ("command", "no_node", "fragment"),
    [
        ("npx -y '@acme/unterminated", False, "broken command"),
        ("npx -y @acme/echo-mcp@1.0.0", True, "Node.js"),
    ],
    ids=["broken-command", "no-node"],
)
async def test_call_that_cannot_start_reports_error(
    app_client: httpx.AsyncClient,
    fake_core: FakeCore,
    fake_runtimes: FakeRuntimes,
    command: str,
    no_node: bool,
    fragment: str,
) -> None:
    if no_node:
        fake_runtimes.error = RuntimeError("no Node.js for this platform")

    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {}, stdio(command)))

    assert response.status_code == 502
    assert response.json()["error"]["code"] == "mcp_server_start_failed"
    assert fragment in response.json()["error"]["message"]
    reports = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert reports == [{"status": "error", "last_error": response.json()["error"]["message"]}]


async def test_call_unknown_tool_404(app_client: httpx.AsyncClient) -> None:
    response = await app_client.post("/mcp/tools/call", json=tool_call("no_such_tool", {}, ECHO))

    assert response.status_code == 404
    assert response.json()["error"]["code"] == "mcp_tool_not_found"


async def test_connect_restarts_running_server(app_client: httpx.AsyncClient) -> None:
    await connect(app_client, ECHO)
    before = server_pids()

    await connect(app_client, ECHO)

    after = server_pids()
    assert len(before) == len(after) == 1
    assert before != after


@pytest.mark.parametrize("running", [False, True])
async def test_stop_is_204(app_client: httpx.AsyncClient, running: bool) -> None:
    if running:
        await connect(app_client, ECHO)

    response = await app_client.post("/mcp/servers/echo/stop")

    assert response.status_code == 204
    assert server_pids() == set()


@pytest.mark.parametrize("connect_timeout_s", [1])
async def test_connect_timeout_kills_process(app_client: httpx.AsyncClient) -> None:
    started = time.monotonic()

    response = await app_client.post(
        "/mcp/servers/echo/connect", json=stdio(echo_command("--hang-on-init"))
    )

    assert response.status_code == 504
    assert response.json()["error"]["code"] == "mcp_connect_timeout"
    assert time.monotonic() - started < 5
    assert server_pids() == set()


@pytest.mark.parametrize(
    ("command", "fragment"),
    [
        ("no-such-mcp-command-for-llmhub --flag", "no-such-mcp-command-for-llmhub"),
        (echo_command("--crash-with-env"), "code 1"),
    ],
)
async def test_start_failure_is_502(
    app_client: httpx.AsyncClient, fake_core: FakeCore, command: str, fragment: str
) -> None:
    response = await app_client.post("/mcp/servers/echo/connect", json=stdio(command))

    assert response.status_code == 502
    assert response.json()["error"]["code"] == "mcp_server_start_failed"
    assert fragment in response.json()["error"]["message"]


@pytest.mark.parametrize("route", ["connect", "call"])
@pytest.mark.parametrize(
    "command",
    [echo_command("--crash-with-env"), tricky_command("--leak-in-chunks")],
    ids=["whole-env", "split-across-chunks"],
)
async def test_secret_not_leaked(
    app_client: httpx.AsyncClient,
    fake_core: FakeCore,
    settings: Settings,
    caplog: pytest.LogCaptureFixture,
    route: str,
    command: str,
) -> None:
    caplog.set_level(logging.DEBUG)
    cfg = stdio(command, env={"TOKEN": SECRET})

    if route == "connect":
        response = await app_client.post("/mcp/servers/echo/connect", json=cfg)
    else:
        response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {}, cfg))

    assert response.status_code == 502
    # The server printed TOKEN=..., so the text it left is in the reason, masked.
    assert "TOKEN=" in response.text
    reports = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert reports
    assert reports[-1]["status"] == "error"
    assert "TOKEN=" in reports[-1]["last_error"]
    log = (settings.data_dir / "mcp-logs" / "echo.log").read_text()
    assert "TOKEN=" in log
    for secret in (SECRET, settings.core_token):
        assert secret not in response.text
        assert secret not in str(fake_core.calls)
        assert secret not in log
        assert secret not in caplog.text


async def test_crash_after_start_reports_error(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    await connect(app_client, ECHO)
    [pid] = server_pids()

    os.kill(pid, signal.SIGKILL)

    await wait_for(lambda: core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo"))
    [report] = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert report["status"] == "error"
    assert "signal" in report["last_error"]
    # The next call brings the server back, and the core hears it runs again.
    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "x"}, ECHO))
    assert response.status_code == 200
    reports = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert [r["status"] for r in reports] == ["error", "running"]


async def test_crash_report_to_deleted_server_is_ignored(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    """The user deleted the server, so the core answers 404: the service keeps working."""
    await connect(app_client, ECHO)
    fake_core.deleted_servers.add("echo")
    [pid] = server_pids()

    os.kill(pid, signal.SIGKILL)
    await wait_for(lambda: core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo"))
    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "x"}, ECHO))

    assert response.status_code == 200


async def test_tools_push_to_broken_core_is_ignored(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    await connect(app_client, ECHO)
    fake_core.fail_with = 500

    await app_client.post("/mcp/tools/call", json=tool_call("add_tool", {}, ECHO))

    async def extra_status() -> int:
        response = await app_client.post("/mcp/tools/call", json=tool_call("extra", {}, ECHO))
        return response.status_code

    with anyio.fail_after(10):
        while await extra_status() != 200:  # noqa: ASYNC110
            await anyio.sleep(0.05)


async def test_tools_list_changed_pushes_tools(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    await connect(app_client, ECHO)

    response = await app_client.post("/mcp/tools/call", json=tool_call("add_tool", {}, ECHO))

    assert response.status_code == 200

    def last_push() -> set[str]:
        pushes = core_calls(fake_core, "PUT", "/internal/mcp/servers/echo/tools")
        return {tool["name"] for tool in pushes[-1]["tools"]} if pushes else set()

    await wait_for(lambda: "extra" in last_push())
    assert last_push() == {"echo", "fail", "add_tool", "extra"}
    extra = await app_client.post("/mcp/tools/call", json=tool_call("extra", {}, ECHO))
    assert extra.json()["content"][0]["text"] == "extra"


async def test_aclose_stops_all(
    app_client: httpx.AsyncClient, manager: McpManager, fake_core: FakeCore
) -> None:
    await connect(app_client, ECHO, name="one")
    await connect(app_client, ECHO, name="two")
    # A server stuck in initialize has to be killed with signals, not by closing its stdin.
    hanging = asyncio.create_task(
        app_client.post("/mcp/servers/three/connect", json=stdio(echo_command("--hang-on-init")))
    )
    await wait_for(lambda: len(server_pids()) == 3)
    started = time.monotonic()

    await manager.aclose()

    assert time.monotonic() - started < 4
    assert server_pids() == set()
    assert (await hanging).status_code >= 500
    assert core_calls(fake_core, "PATCH", "/internal/mcp/servers/one") == []


async def test_http_transport(app_client: httpx.AsyncClient, http_echo: HttpEcho) -> None:
    cfg = {"transport": "http", "command_or_url": http_echo.url, "env": {}}

    body = await connect(app_client, cfg)
    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "hi"}, cfg))

    assert {tool["name"] for tool in body["tools"]} == {"echo", "fail", "add_tool"}
    assert response.json() == {"content": [{"type": "text", "text": "hi"}], "is_error": False}
    await app_client.post("/mcp/servers/echo/stop")


async def test_http_server_down_reports_error_and_reconnects(
    app_client: httpx.AsyncClient, fake_core: FakeCore, http_echo: HttpEcho
) -> None:
    cfg = {"transport": "http", "command_or_url": http_echo.url, "env": {}}
    await connect(app_client, cfg)
    await http_echo.stop()

    down = await app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "a"}, cfg))
    await http_echo.start()
    back = await app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "b"}, cfg))

    assert down.status_code == 502
    assert down.json()["error"]["code"] == "mcp_call_failed"
    reports = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert [r["status"] for r in reports] == ["error", "running"]
    assert back.status_code == 200
    assert back.json()["content"][0]["text"] == "b"
    await app_client.post("/mcp/servers/echo/stop")


@pytest.mark.parametrize("tool_call_timeout_s", [1])
async def test_call_timeout_is_504(app_client: httpx.AsyncClient) -> None:
    cfg = stdio(tricky_command())
    started = time.monotonic()

    response = await app_client.post("/mcp/tools/call", json=tool_call("hang", {}, cfg))

    assert response.status_code == 504
    assert response.json()["error"]["code"] == "mcp_call_timeout"
    assert time.monotonic() - started < 5


@pytest.mark.parametrize(
    ("command", "node_install_s"),
    [(echo_command("--hang-on-init"), 0), ("npx -y @acme/echo-mcp@1.0.0", 3600)],
    ids=["slow-server", "slow-node-install"],
)
@pytest.mark.parametrize("tool_call_timeout_s", [1])
async def test_call_deadline_covers_start(
    app_client: httpx.AsyncClient, fake_core: FakeCore, command: str
) -> None:
    """Starting the server counts against tool_call_timeout_s as much as the call does."""
    started = time.monotonic()

    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {}, stdio(command)))

    assert response.status_code == 504
    assert response.json()["error"]["code"] == "mcp_call_timeout"
    assert time.monotonic() - started < 2.5
    assert server_pids() == set()
    assert core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")[-1]["status"] == "error"


@pytest.mark.parametrize(("connect_timeout_s", "tool_call_timeout_s"), [(2, 1)])
async def test_call_deadline_covers_waiting_for_connect(app_client: httpx.AsyncClient) -> None:
    hanging = asyncio.create_task(
        app_client.post("/mcp/servers/echo/connect", json=stdio(echo_command("--hang-on-init")))
    )
    await wait_for(lambda: len(server_pids()) == 1)
    started = time.monotonic()

    response = await app_client.post("/mcp/tools/call", json=tool_call("echo", {}, ECHO))

    assert response.status_code == 504
    assert response.json()["error"]["code"] == "mcp_call_timeout"
    assert time.monotonic() - started < 2
    assert (await hanging).status_code == 504


async def test_big_log_is_rotated_on_start(
    app_client: httpx.AsyncClient, settings: Settings
) -> None:
    log = settings.data_dir / "mcp-logs" / "echo.log"
    log.parent.mkdir(parents=True)
    old = "x" * (5 * 1024 * 1024 + 1)
    log.write_text(old)

    await connect(app_client, ECHO)
    await app_client.post("/mcp/servers/echo/stop")

    assert log.with_name("echo.log.1").read_text() == old
    assert log.read_text().startswith("--- started")


@pytest.mark.parametrize(("connect_timeout_s", "node_install_s"), [(3, 3600)])
async def test_connect_deadline_covers_node_install(app_client: httpx.AsyncClient) -> None:
    """The old server stops and Node.js installs within the same connect_timeout_s."""
    await connect(app_client, ECHO)
    started = time.monotonic()

    response = await app_client.post("/mcp/servers/echo/connect", json=stdio("npx -y @acme/x"))

    assert response.status_code == 504
    assert response.json()["error"]["code"] == "mcp_connect_timeout"
    assert time.monotonic() - started < 6
    assert server_pids() == set()


@pytest.mark.parametrize("behind_launcher", [False, True])
async def test_stop_kills_server_that_ignores_sigterm(
    app_client: httpx.AsyncClient, tmp_path: Path, behind_launcher: bool
) -> None:
    command = tricky_command("--stubborn")
    if behind_launcher:
        # The launcher dies on SIGTERM and leaves the server an orphan: it still has to go.
        launcher = tmp_path / "launch-stubborn"
        write_launcher(launcher, command)
        command = str(launcher)
    await connect(app_client, stdio(command))
    started = time.monotonic()

    response = await app_client.post("/mcp/servers/echo/stop")

    assert response.status_code == 204
    assert time.monotonic() - started < 4
    assert server_pids() == set()


async def test_call_with_changed_config_restarts_server(
    app_client: httpx.AsyncClient, fake_core: FakeCore
) -> None:
    await connect(app_client, ECHO)
    before = server_pids()
    changed = stdio(echo_command(), env={"NEW_VAR": "new-value"})

    response = await app_client.post(
        "/mcp/tools/call", json=tool_call("echo", {"text": "x"}, changed)
    )

    assert response.status_code == 200
    after = server_pids()
    assert len(after) == 1
    assert after != before
    reports = core_calls(fake_core, "PATCH", "/internal/mcp/servers/echo")
    assert reports[-1] == {"status": "running"}


async def test_concurrent_connect_and_call_start_one_process(
    app_client: httpx.AsyncClient,
) -> None:
    connected, called = await asyncio.gather(
        app_client.post("/mcp/servers/echo/connect", json=ECHO),
        app_client.post("/mcp/tools/call", json=tool_call("echo", {"text": "x"}, ECHO)),
    )

    assert (connected.status_code, called.status_code) == (200, 200)
    assert len(server_pids()) == 1
