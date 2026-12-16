// What only the chat reads from the core; lists other screens show too are in api/queries.ts.
import { useQuery } from "@tanstack/react-query";
import { api, apiList } from "../../api/client";
import type { Conversation, ConversationDetail, Model } from "../../api/types";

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

export function modelLabel(model: Model | undefined, id: string): string {
  return model?.display_name ?? model?.name ?? id.slice(id.indexOf("/") + 1);
}
