from fastapi import APIRouter, Response

from llmhub_integrations.models import ServerConfig, ToolCallRequest, ToolCallResult, ToolInfo
from llmhub_integrations.ports import McpPort


def router(mcp: McpPort) -> APIRouter:
    r = APIRouter()

    @r.post("/mcp/servers/{name}/connect")
    async def connect(name: str, cfg: ServerConfig) -> dict[str, list[ToolInfo]]:
        return {"tools": await mcp.connect(name, cfg)}

    @r.post("/mcp/servers/{name}/stop", status_code=204)
    async def stop(name: str) -> Response:
        await mcp.stop(name)
        return Response(status_code=204)

    @r.post("/mcp/tools/call")
    async def call(req: ToolCallRequest) -> ToolCallResult:
        return await mcp.call(req)

    return r
