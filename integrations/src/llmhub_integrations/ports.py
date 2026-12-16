"""What the HTTP layer and the app's lifespan need from the area services.

The real services in mcp_catalog/, mcp_servers/, local_models/ and runtimes/ match
these structurally; tests of the HTTP layer put recording fakes in their place.
"""

from pathlib import Path
from typing import Protocol

from llmhub_integrations.models import (
    PullRequest,
    SearchHit,
    ServerConfig,
    ToolCallRequest,
    ToolCallResult,
    ToolInfo,
)


class Closable(Protocol):
    async def aclose(self) -> None: ...


class CatalogPort(Closable, Protocol):
    async def start(self) -> None: ...

    def request_refresh(self) -> None: ...


class McpPort(Closable, Protocol):
    async def connect(self, name: str, cfg: ServerConfig) -> list[ToolInfo]: ...

    async def stop(self, name: str) -> None: ...

    async def call(self, req: ToolCallRequest) -> ToolCallResult: ...


class LocalModelsPort(Closable, Protocol):
    async def search(self, query: str) -> list[SearchHit]: ...

    def start_pull(self, req: PullRequest) -> None: ...

    async def delete(self, ollama_name: str) -> None: ...


class RuntimesPort(Closable, Protocol):
    async def ensure_ollama(self) -> str: ...

    # Unlike ensure_ollama, never installs: deleting a model is no reason to download Ollama.
    async def find_ollama(self, *, port_wait_s: float = 20.0) -> str | None: ...

    async def ensure_node(self) -> Path: ...

    def uvx_path(self) -> Path: ...
