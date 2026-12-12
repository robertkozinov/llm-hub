import asyncio
import contextlib
import os
import shutil
import subprocess
import sys
from collections.abc import Mapping, Sequence
from pathlib import Path
from platform import machine as host_machine
from typing import Protocol
from urllib.parse import urlsplit

import anyio
import httpx

from llmhub_integrations.runtimes import node, ollama
from llmhub_integrations.runtimes.download import unavailable
from llmhub_integrations.settings import Settings


class System(Protocol):
    """Actions on the OS that Runtimes takes; tests put a recording implementation here."""

    def find_app(self, name: str) -> Path | None:
        """The installed macOS application bundle (`Ollama` → /Applications/Ollama.app)."""
        ...

    async def open_app(self, app: Path) -> None: ...

    def which(self, command: str) -> Path | None: ...

    def spawn_detached(
        self, argv: Sequence[str], *, env: Mapping[str, str] | None = None, log: Path | None = None
    ) -> int:
        """Start a process in its own session, so it outlives the service; returns its pid.

        `env` is added to the service's own environment.
        """
        ...

    async def port_open(self, host: str, port: int) -> bool: ...


class OsSystem:
    def __init__(self) -> None:
        # Kept so the children are reaped by subprocess, not left as zombies or
        # reported as "still running" when the Popen objects are collected.
        self._children: list[subprocess.Popen[bytes]] = []

    def find_app(self, name: str) -> Path | None:
        for apps in (Path("/Applications"), Path.home() / "Applications"):
            bundle = apps / f"{name}.app"
            if bundle.is_dir():
                return bundle
        return None

    async def open_app(self, app: Path) -> None:
        proc = await asyncio.create_subprocess_exec(
            "open", "-a", str(app), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
        )
        if code := await proc.wait():
            raise OSError(f"open -a {app.name} exited with code {code}")

    def which(self, command: str) -> Path | None:
        found = shutil.which(command)
        return Path(found) if found else None

    def spawn_detached(
        self, argv: Sequence[str], *, env: Mapping[str, str] | None = None, log: Path | None = None
    ) -> int:
        if log is not None:
            log.parent.mkdir(parents=True, exist_ok=True)
        with open(log or os.devnull, "ab") as out:
            child = subprocess.Popen(
                argv,
                stdin=subprocess.DEVNULL,
                stdout=out,
                stderr=subprocess.STDOUT,
                env={**os.environ, **(env or {})},
                start_new_session=True,
            )
        self._children.append(child)
        return child.pid

    async def port_open(self, host: str, port: int) -> bool:
        try:
            _, writer = await asyncio.wait_for(asyncio.open_connection(host, port), timeout=1)
        except (OSError, TimeoutError):
            return False
        writer.close()
        with contextlib.suppress(OSError):
            await writer.wait_closed()
        return True


class OllamaRuntime(Protocol):
    """What local models need from Runtimes: RuntimesPort plus a lookup that never installs."""

    async def ensure_ollama(self) -> str: ...

    async def find_ollama(self, *, port_wait_s: float = 20.0) -> str | None: ...


class Runtimes:
    """Ollama and Node.js, found on the machine or installed under data_dir on first need.

    An Ollama the service starts runs in its own session and is not stopped on aclose:
    it outlives restarts of the service, which finds it again by its port. Models stay
    in the standard ~/.ollama, shared with an Ollama the user runs.
    """

    def __init__(
        self,
        settings: Settings,
        http: httpx.AsyncClient,
        system: System | None = None,
        *,
        platform: str = sys.platform,
        machine: str | None = None,
        environ: Mapping[str, str] | None = None,
        start_timeout_s: float = 30.0,
    ) -> None:
        self._settings = settings
        self._http = http
        self._system: System = system or OsSystem()
        self._platform = platform
        self._machine = machine or host_machine()
        self._environ = os.environ if environ is None else environ
        self._start_timeout_s = start_timeout_s
        self._dir = settings.data_dir / "runtimes"
        # Callers come at once (a pull and a delete, several npx servers): one install each.
        self._ollama_lock = asyncio.Lock()
        self._node_lock = asyncio.Lock()

    async def ensure_ollama(self) -> str:
        """URL of a running Ollama: found, started or installed."""
        url, host, port = self._ollama_address()
        if await self._system.port_open(host, port):
            return url
        async with self._ollama_lock:
            if await self._system.port_open(host, port):
                return url
            binary = self._local_ollama() or await self._install_ollama()
            await self._start_ollama(binary)
            if await self._port_opens(host, port, self._start_timeout_s):
                return url
        raise unavailable(f"Ollama did not start in {self._start_timeout_s:g} s")

    async def find_ollama(self, *, port_wait_s: float = 20.0) -> str | None:
        """URL of Ollama if it is on this machine, started if needed; None if it is not.

        Never installs and never waits for an install another caller runs: a model is
        not in an Ollama that is not installed yet, so there is nothing to wait for.
        """
        url, host, port = self._ollama_address()
        if await self._system.port_open(host, port):
            return url
        binary = self._local_ollama()
        if binary is None:
            return None
        # Held: someone is starting this same Ollama; its port is all that is needed.
        if not self._ollama_lock.locked():
            async with self._ollama_lock:
                if not await self._system.port_open(host, port):
                    await self._start_ollama(binary)
        if await self._port_opens(host, port, port_wait_s):
            return url
        raise unavailable(f"Ollama did not start in {port_wait_s:g} s")

    def _ollama_address(self) -> tuple[str, str, int]:
        url = self._settings.ollama_url
        parts = urlsplit(url)
        return url, parts.hostname or "127.0.0.1", parts.port or 11434

    def _local_ollama(self) -> Path | None:
        """The app bundle or the binary to start Ollama from, without downloading."""
        installed = self._dir / "ollama" / "ollama"
        return (
            self._system.find_app("Ollama")
            or self._system.which("ollama")
            or (installed if installed.is_file() else None)
        )

    async def _install_ollama(self) -> Path:
        if self._platform != "darwin":
            raise unavailable("Ollama is not installed: get it from https://ollama.com/download")
        return await ollama.install(self._http, self._dir / "ollama")

    async def _start_ollama(self, found: Path) -> None:
        _, host, port = self._ollama_address()
        try:
            if found.suffix == ".app":
                await self._system.open_app(found)
                return
            self._system.spawn_detached(
                [str(found), "serve"],
                env={"OLLAMA_HOST": f"{host}:{port}"},
                log=self._settings.data_dir / "logs" / "ollama.log",
            )
        except OSError as e:
            raise unavailable(f"cannot start Ollama: {e}") from e

    async def _port_opens(self, host: str, port: int, timeout_s: float) -> bool:
        with anyio.move_on_after(timeout_s):
            while True:
                if await self._system.port_open(host, port):
                    return True
                await anyio.sleep(0.1)
        return False

    async def ensure_node(self) -> Path:
        """Directory with npx: from PATH or installed under data_dir.

        The installed npx is a script run by `node`, so callers put this directory
        first in the PATH of the process, not only call npx by its path.
        """
        npx = self._system.which("npx")
        if npx is not None:
            return npx.parent
        async with self._node_lock:
            dest = self._dir / "node"
            if (dest / "bin" / "npx").is_file():
                return dest / "bin"
            return await node.install(
                self._http, dest, platform=self._platform, machine=self._machine
            )

    def uvx_path(self) -> Path:
        uvx = self._system.which("uvx")
        if uvx is not None:
            return uvx
        # `uv run`, which starts the service, puts its own path into UV; uvx ships with it.
        uv = self._environ.get("UV")
        if uv:
            return Path(uv).with_name("uvx")
        raise unavailable("uvx not found: install uv (https://docs.astral.sh/uv/)")

    async def aclose(self) -> None:
        pass
