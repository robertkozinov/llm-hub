"""Stand-ins for the area services, for tests of the HTTP layer only.

Each method records its call into a list shared by all fakes, so a test sees in one
place which service the route reached, with what, and in which order they closed.
"""

from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, ClassVar

import anyio

from llmhub_integrations.models import (
    PullRequest,
    SearchHit,
    ServerConfig,
    ToolCallRequest,
    ToolCallResult,
    ToolInfo,
)

Calls = list[tuple[Any, ...]]

TOOL = ToolInfo(
    name="create_issue", description="Create a GitHub issue", input_schema={"type": "object"}
)
CALL_RESULT = ToolCallResult(
    content=[{"type": "text", "text": "Issue #12 created"}], is_error=False
)
SEARCH_HIT = SearchHit(
    hf_repo="bartowski/Llama-3.2-3B-Instruct-GGUF",
    quantizations=["Q4_K_M", "Q8_0"],
    size_bytes=2019373888,
    downloads=None,
)


@dataclass
class _Fake:
    name: ClassVar[str]
    calls: Calls
    error: Exception | None = None
    # Set: aclose waits for it after recording the call, as a slow process shutdown would.
    close_hold: anyio.Event | None = None
    close_error: Exception | None = None
    closed: anyio.Event = field(default_factory=anyio.Event)

    def _record(self, *call: Any) -> None:
        if self.error is not None:
            raise self.error
        self.calls.append(call)

    async def aclose(self) -> None:
        self.calls.append((f"{self.name}.aclose",))
        self.closed.set()
        if self.close_hold is not None:
            await self.close_hold.wait()
        if self.close_error is not None:
            raise self.close_error


@dataclass
class FakeCatalog(_Fake):
    name = "catalog"
    started: bool = False

    async def start(self) -> None:
        self.started = True

    def request_refresh(self) -> None:
        self._record("catalog.request_refresh")


@dataclass
class FakeMcp(_Fake):
    name = "mcp"
    tools: list[ToolInfo] = field(default_factory=lambda: [TOOL])
    # Set: connect waits for it after recording the call, as a slow npx download would.
    hold: anyio.Event | None = None

    async def connect(self, name: str, cfg: ServerConfig) -> list[ToolInfo]:
        self._record("mcp.connect", name, cfg)
        if self.hold is not None:
            await self.hold.wait()
        return self.tools

    async def stop(self, name: str) -> None:
        self._record("mcp.stop", name)

    async def call(self, req: ToolCallRequest) -> ToolCallResult:
        self._record("mcp.call", req)
        return CALL_RESULT


@dataclass
class FakeLocalModels(_Fake):
    name = "local_models"

    async def search(self, query: str) -> list[SearchHit]:
        self._record("local_models.search", query)
        return [SEARCH_HIT]

    def start_pull(self, req: PullRequest) -> None:
        self._record("local_models.start_pull", req)

    async def delete(self, ollama_name: str) -> None:
        self._record("local_models.delete", ollama_name)


@dataclass
class FakeRuntimes(_Fake):
    name = "runtimes"
    ollama_url: str = "http://127.0.0.1:11434"
    node_dir: Path = Path("/opt/node/bin")
    uvx: Path = Path("/opt/uv/uvx")

    async def ensure_ollama(self) -> str:
        self._record("runtimes.ensure_ollama")
        return self.ollama_url

    async def find_ollama(self, *, port_wait_s: float = 20.0) -> str | None:
        self._record("runtimes.find_ollama")
        return self.ollama_url

    async def ensure_node(self) -> Path:
        self._record("runtimes.ensure_node")
        return self.node_dir

    def uvx_path(self) -> Path:
        return self.uvx
