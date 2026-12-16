// Provider keys: api.md, section 3. The list itself is in api/queries.ts.
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { providersKey } from "../../api/queries";
import type { AddProviderKey, AddProviderKeyResult } from "../../api/types";

/**
 * Adds or replaces a key; the core checks it against the provider before saving. The key is
 * the mutation's variables, so the mutation leaves the cache as soon as nobody watches it
 * (gcTime 0) and the sheet resets it once it has the answer.
 */
export function useSaveKey() {
  const queryClient = useQueryClient();
  return useMutation({
    gcTime: 0,
    mutationFn: (body: AddProviderKey) =>
      api<AddProviderKeyResult>("/api/providers", { method: "POST", json: body }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: providersKey }),
  });
}

export function useRemoveKey() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (code: string) =>
      api<unknown>(`/api/providers/${encodeURIComponent(code)}`, { method: "DELETE" }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: providersKey }),
  });
}
