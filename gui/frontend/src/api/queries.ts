// Lists more than one screen shows. One key per route: a change made on one screen (a key
// added, a server connected, a skill renamed) reaches the others through the shared cache.
import { useQuery, type Query } from "@tanstack/react-query";
import { apiList } from "./client";
import type { McpServer, Provider, Skill } from "./types";

export const providersKey = ["providers"] as const;

export function useProviders() {
  return useQuery({ queryKey: providersKey, queryFn: () => apiList<Provider>("/api/providers") });
}

export const skillsKey = ["skills"] as const;
/** How many chats use each skill (the skills screen walks all chats for it). */
export const skillUsageKey = ["skill-usage"] as const;

// The core orders skills by name in byte order (SQLite BINARY); the screens keep that order
// when a skill is added or renamed in the cache.
const byName = (a: Skill, b: Skill) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
const sortSkills = (skills: Skill[]) => [...skills].sort(byName);

export function useSkills() {
  return useQuery({
    queryKey: skillsKey,
    queryFn: () => apiList<Skill>("/api/skills"),
    select: sortSkills,
  });
}

export const mcpServersKey = ["mcp", "servers"] as const;

export function useMcpServers({
  refetchInterval,
}: { refetchInterval?: (servers: McpServer[] | undefined) => number | false } = {}) {
  return useQuery({
    queryKey: mcpServersKey,
    queryFn: () => apiList<McpServer>("/api/mcp/servers"),
    refetchInterval: (q: Query<McpServer[]>) => refetchInterval?.(q.state.data) ?? false,
    // 503 integrations_unavailable would only be repeated: the MCP screen shows a banner with
    // its own retry, the chat leaves MCP out of its summary.
    retry: false,
  });
}
