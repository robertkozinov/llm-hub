// What the chat reads from the core. Keys start with "chat" so that other screens' caches of
// the same routes, with their own shapes, never mix with these.
import { useQuery } from "@tanstack/react-query";
import { api, apiList } from "../../api/client";
import type {
  Conversation,
  ConversationDetail,
  McpServer,
  Model,
  Provider,
  Skill,
} from "../../api/types";

export const conversationsKey = ["conversations"] as const;

export function useConversations() {
  return useQuery({
    queryKey: conversationsKey,
    queryFn: () => apiList<Conversation>("/api/conversations?limit=50"),
  });
}

export const conversationKey = (id: number) => ["chat", "conversation", id] as const;

export function useConversation(id: number | null) {
  return useQuery({
    queryKey: conversationKey(id ?? 0),
    queryFn: () => api<ConversationDetail>(`/api/conversations/${id}`),
    enabled: id !== null,
    // The history is read once when the chat opens; live turns add to it on screen. Dropped
    // when the chat closes, so the next opening reads it again.
    staleTime: Infinity,
    gcTime: 0,
  });
}

export function useModels() {
  return useQuery({ queryKey: ["chat", "models"], queryFn: () => apiList<Model>("/api/models") });
}

export function useSkills() {
  return useQuery({ queryKey: ["chat", "skills"], queryFn: () => apiList<Skill>("/api/skills") });
}

export function useProviders() {
  return useQuery({
    queryKey: ["chat", "providers"],
    queryFn: () => apiList<Provider>("/api/providers"),
  });
}

export function useMcpServers() {
  return useQuery({
    queryKey: ["chat", "mcp-servers"],
    queryFn: () => apiList<McpServer>("/api/mcp/servers"),
    // 503 integrations_unavailable: the summary leaves MCP out instead of retrying.
    retry: false,
  });
}

export function modelLabel(model: Model | undefined, id: string): string {
  return model?.display_name ?? model?.name ?? id.slice(id.indexOf("/") + 1);
}
