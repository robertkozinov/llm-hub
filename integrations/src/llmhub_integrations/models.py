from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field


class _Input(BaseModel):
    """A body from the core: an unknown field is a typo, not something to drop."""

    model_config = ConfigDict(extra="forbid")


class ServerConfig(_Input):
    transport: Literal["stdio", "http"]
    command_or_url: str
    # Values are secrets (API keys): kept out of repr, so out of logs and tracebacks.
    env: dict[str, str] = Field(repr=False)


class ToolCallRequest(ServerConfig):
    server: str
    tool: str
    arguments: dict[str, Any]


class PullRequest(_Input):
    hf_repo: str
    quantization: str
    ollama_name: str


class ToolInfo(BaseModel):
    name: str
    description: str = ""
    input_schema: dict[str, Any] | None = None


class ToolCallResult(BaseModel):
    content: list[dict[str, Any]]
    is_error: bool


class CatalogEntry(BaseModel):
    registry_name: str
    version: str = ""
    description: str = ""
    package_type: Literal["npm", "pypi", "remote", ""] = ""
    is_recommended: bool = False
    run_config: dict[str, Any] = Field(default_factory=dict)


class SearchHit(BaseModel):
    hf_repo: str
    quantizations: list[str]
    size_bytes: int | None
    downloads: int | None


class ModelStatus(BaseModel):
    hf_repo: str
    quantization: str | None
    ollama_name: str
    status: Literal["downloading", "ready", "error"]
    progress: float | None = None
    size_bytes: int | None = None
    error: str | None = None
