from collections.abc import Mapping, Sequence
from pathlib import Path
from typing import Protocol

import httpx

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
        """Start a process in its own session, so it outlives the service; returns its pid."""
        ...

    async def port_open(self, host: str, port: int) -> bool: ...


# Task I3 fills this in.
class OsSystem:
    def find_app(self, name: str) -> Path | None:
        raise NotImplementedError

    async def open_app(self, app: Path) -> None:
        raise NotImplementedError

    def which(self, command: str) -> Path | None:
        raise NotImplementedError

    def spawn_detached(
        self, argv: Sequence[str], *, env: Mapping[str, str] | None = None, log: Path | None = None
    ) -> int:
        raise NotImplementedError

    async def port_open(self, host: str, port: int) -> bool:
        raise NotImplementedError


# Task I3 fills this in.
class Runtimes:
    def __init__(
        self, settings: Settings, http: httpx.AsyncClient, system: System | None = None
    ) -> None:
        self._settings = settings
        self._http = http
        self._system: System = system or OsSystem()

    async def ensure_ollama(self) -> str:
        """URL of a running Ollama: found, started or installed."""
        raise NotImplementedError

    async def ensure_node(self) -> Path:
        """Directory with npx: from PATH or installed under data_dir."""
        raise NotImplementedError

    def uvx_path(self) -> Path:
        raise NotImplementedError

    async def aclose(self) -> None:
        pass
