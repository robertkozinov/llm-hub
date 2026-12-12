from llmhub_integrations.core_client import CoreClient
from llmhub_integrations.models import ServerConfig, ToolCallRequest, ToolCallResult, ToolInfo
from llmhub_integrations.ports import RuntimesPort
from llmhub_integrations.settings import Settings


# Task I2 fills this in. Errors are ApiError: mcp_server_start_failed 502,
# mcp_connect_timeout 504, mcp_tool_not_found 404.
class McpManager:
    def __init__(self, settings: Settings, core: CoreClient, runtimes: RuntimesPort) -> None:
        self._settings = settings
        self._core = core
        self._runtimes = runtimes

    async def connect(self, name: str, cfg: ServerConfig) -> list[ToolInfo]:
        """Start the server, restarting it if it runs, within connect_timeout_s."""
        raise NotImplementedError

    async def stop(self, name: str) -> None:
        raise NotImplementedError

    async def call(self, req: ToolCallRequest) -> ToolCallResult:
        """Start the server first if it does not run; a tool's own error is is_error."""
        raise NotImplementedError

    async def aclose(self) -> None:
        pass
