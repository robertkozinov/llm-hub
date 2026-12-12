// MCP catalog, servers and tools (task G3 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type { McpServer, McpServerPatch, NewMcpServer, ToolPermission } from "../../api/types";
import { catalog, mcpServers, mcpTools } from "../data/mcp";
import { apiError, list, noContent } from "./respond";

const NAME = /^[A-Za-z0-9][A-Za-z0-9-]{0,31}$/;
const notFound = () => apiError(404, "mcp_server_not_found", "MCP server not found");

function find(name: string | readonly string[] | undefined) {
  return mcpServers.find((s) => s.name === name);
}

export const handlers: HttpHandler[] = [
  http.get("/api/mcp/catalog", ({ request }) => {
    const params = new URL(request.url).searchParams;
    const query = (params.get("query") ?? "").toLowerCase();
    const recommended = params.get("recommended");
    const entries = catalog
      .filter((e) => recommended !== "true" || e.is_recommended)
      .filter(
        (e) =>
          e.registry_name.toLowerCase().includes(query) ||
          e.description.toLowerCase().includes(query),
      );
    return list(entries);
  }),
  http.post("/api/mcp/catalog/refresh", () => new HttpResponse(null, { status: 202 })),
  http.get("/api/mcp/servers", () => list(mcpServers)),
  http.post("/api/mcp/servers", async ({ request }) => {
    const body = (await request.json()) as NewMcpServer;
    if (!NAME.test(body.name)) return apiError(400, "invalid_parameter", "bad server name", "name");
    if (find(body.name)) return apiError(409, "mcp_server_name_taken", "server name is taken");
    const created: McpServer = {
      name: body.name,
      catalog_entry: "catalog_entry" in body ? body.catalog_entry : null,
      transport: "transport" in body ? body.transport : "stdio",
      command_or_url: "command_or_url" in body ? body.command_or_url : "npx -y …",
      enabled: true,
      status: "stopped",
      last_error: null,
      tools: 0,
    };
    return HttpResponse.json(created, { status: 201 });
  }),
  http.patch("/api/mcp/servers/:name", async ({ params, request }) => {
    const server = find(params.name);
    if (!server) return notFound();
    const patch = (await request.json()) as McpServerPatch;
    const enabled = patch.enabled ?? server.enabled;
    return HttpResponse.json({ ...server, enabled, status: enabled ? server.status : "stopped" });
  }),
  http.delete("/api/mcp/servers/:name", ({ params }) =>
    find(params.name) ? noContent() : notFound(),
  ),
  http.post("/api/mcp/servers/:name/sync", ({ params }) => {
    const server = find(params.name);
    if (!server) return notFound();
    if (!server.enabled) return apiError(409, "mcp_server_disabled", "server is disabled");
    return HttpResponse.json({ ...server, status: "running", last_error: null });
  }),
  http.get("/api/mcp/servers/:name/tools", ({ params }) =>
    find(params.name) ? list(mcpTools[String(params.name)] ?? []) : notFound(),
  ),
  http.patch("/api/mcp/servers/:name/tools/:tool", async ({ params, request }) => {
    if (!find(params.name)) return notFound();
    const tool = (mcpTools[String(params.name)] ?? []).find((t) => t.name === params.tool);
    if (!tool) return apiError(404, "mcp_tool_not_found", "tool not found");
    const { permission } = (await request.json()) as { permission: ToolPermission };
    if (!["ask", "allow", "deny"].includes(permission)) {
      return apiError(400, "invalid_permission", "bad permission", "permission");
    }
    return HttpResponse.json({ ...tool, permission });
  }),
];
