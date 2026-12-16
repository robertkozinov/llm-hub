"""What the OS sees: the test MCP servers running in this test's process group."""

import os
import shlex
import subprocess
import sys
from pathlib import Path

from tests.fakes import echo_mcp_server
from tests.mcp_servers import tricky_mcp_server

ECHO_PATH = echo_mcp_server.__file__
TRICKY_PATH = tricky_mcp_server.__file__


def echo_command(*args: str) -> str:
    return shlex.join([sys.executable, ECHO_PATH, *args])


def tricky_command(*args: str) -> str:
    return shlex.join([sys.executable, TRICKY_PATH, *args])


def write_launcher(path: Path, command: str) -> None:
    """A stand-in for npx or uvx: a shell that stays the parent of the server, as npx does."""
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(f"#!/bin/sh\n{command}\n")
    path.chmod(0o755)


def server_pids() -> set[int]:
    """Live test servers in this process group, whoever their parent is now.

    By group, not by parent: a server orphaned by its launcher is reparented to init,
    and it must not escape the check. Zombies show no script path, so do not count.
    """
    out = subprocess.run(
        ["ps", "-A", "-o", "pid=,pgid=,command="],
        capture_output=True,
        text=True,
        check=True,
    ).stdout
    group = os.getpgid(0)
    pids = set()
    for line in out.splitlines():
        pid, pgid, command = line.split(maxsplit=2)
        if int(pgid) == group and (ECHO_PATH in command or TRICKY_PATH in command):
            pids.add(int(pid))
    return pids
