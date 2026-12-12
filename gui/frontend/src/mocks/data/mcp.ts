// What figures 12, 13 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { CatalogEntry, McpServer, McpTool } from "../../api/types";

export const catalog: CatalogEntry[] = [
  {
    registry_name: "io.github.modelcontextprotocol/server-filesystem",
    version: "1.2.0",
    description: "Чтение и запись файлов в выбранных папках",
    package_type: "npm",
    is_recommended: true,
  },
  {
    registry_name: "io.github.modelcontextprotocol/server-fetch",
    version: "0.6.3",
    description: "Загрузка веб-страниц в виде текста",
    package_type: "pypi",
    is_recommended: true,
  },
  {
    registry_name: "io.github.modelcontextprotocol/server-git",
    version: "0.6.2",
    description: "История, диффы и ветки репозитория",
    package_type: "pypi",
    is_recommended: true,
  },
  {
    registry_name: "io.github.modelcontextprotocol/server-time",
    version: "0.6.2",
    description: "Текущее время и часовые пояса",
    package_type: "pypi",
    is_recommended: true,
  },
  {
    registry_name: "io.github.modelcontextprotocol/server-memory",
    version: "0.6.3",
    description: "Граф знаний для долговременной памяти",
    package_type: "npm",
    is_recommended: false,
  },
  {
    registry_name: "com.example/remote-example",
    version: "1.0.0",
    description: "Удалённый сервер",
    package_type: "remote",
    is_recommended: false,
  },
];

export const mcpServers: McpServer[] = [
  {
    name: "filesystem",
    catalog_entry: "io.github.modelcontextprotocol/server-filesystem",
    transport: "stdio",
    command_or_url: "npx -y @modelcontextprotocol/server-filesystem@1.2.0 /Users/me/docs",
    enabled: true,
    status: "running",
    last_error: null,
    tools: 6,
  },
  {
    name: "github",
    catalog_entry: "io.github.github/github-mcp-server",
    transport: "stdio",
    command_or_url: "npx -y @github/mcp-server",
    enabled: true,
    status: "running",
    last_error: null,
    tools: 14,
  },
  {
    name: "postgres",
    catalog_entry: null,
    transport: "stdio",
    command_or_url: "npx -y @modelcontextprotocol/server-postgres postgresql://localhost/app",
    enabled: true,
    status: "error",
    last_error: "connection refused",
    tools: 0,
  },
  {
    name: "fetch",
    catalog_entry: null,
    transport: "http",
    command_or_url: "http://127.0.0.1:8931/mcp",
    enabled: false,
    status: "stopped",
    last_error: null,
    tools: 1,
  },
];

const fsTool = (name: string, description: string): McpTool => ({
  name,
  description,
  input_schema: { type: "object", properties: { path: { type: "string" } } },
  permission: name === "read_file" || name === "list_directory" ? "allow" : "ask",
});

export const mcpTools: Record<string, McpTool[]> = {
  filesystem: [
    fsTool("read_file", "Read a file"),
    fsTool("write_file", "Write a file"),
    fsTool("list_directory", "List a directory"),
    fsTool("search_files", "Search files by name"),
    fsTool("move_file", "Move or rename a file"),
    fsTool("get_file_info", "File size and dates"),
  ],
};
