from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any


@dataclass
class FakeSystem:
    """The OS as Runtimes sees it: what is installed, and a record of what was started.

    Starting Ollama (opening the app or spawning `ollama serve`) makes its port answer,
    unless `starts` is False: an Ollama that crashes on start.
    """

    apps: dict[str, Path] = field(default_factory=dict)
    commands: dict[str, Path] = field(default_factory=dict)
    ollama_running: bool = False
    starts: bool = True
    actions: list[tuple[Any, ...]] = field(default_factory=list)
    spawned_env: dict[str, str] | None = None

    def find_app(self, name: str) -> Path | None:
        return self.apps.get(name)

    async def open_app(self, app: Path) -> None:
        self.actions.append(("open_app", app))
        self.ollama_running = self.starts

    def which(self, command: str) -> Path | None:
        return self.commands.get(command)

    def spawn_detached(
        self, argv: Sequence[str], *, env: Mapping[str, str], log: Path | None = None
    ) -> int:
        self.actions.append(("spawn", *argv))
        self.spawned_env = dict(env)
        self.ollama_running = self.starts
        return 4242

    async def port_open(self, host: str, port: int) -> bool:
        return self.ollama_running
