// Providers and their keys: api.md, section 3.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { appInfoKey } from "../../api/app";
import { api, apiList } from "../../api/client";
import type { AddProviderKey, AddProviderKeyResult, Provider } from "../../api/types";

export const providersKey = ["providers"] as const;

/** As often as the menu bar checks serve (internal/tray). */
const GATEWAY_POLL_MS = 3000;

export function useProviders() {
  return useQuery({ queryKey: providersKey, queryFn: () => apiList<Provider>("/api/providers") });
}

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

/** Polls the app's answer: the gateway may be switched from the menu bar or the CLI. */
export function useFollowGateway(running: boolean | undefined) {
  const queryClient = useQueryClient();
  useEffect(() => {
    const timer = setInterval(
      () => void queryClient.invalidateQueries({ queryKey: appInfoKey }),
      GATEWAY_POLL_MS,
    );
    return () => clearInterval(timer);
  }, [queryClient]);
  // Lists of the core answer core_not_running while serve is down, and come back with it.
  // Only a change counts: the first answer finds the list loading already.
  const seen = useRef(running);
  useEffect(() => {
    if (running === undefined) return;
    if (seen.current !== undefined && seen.current !== running) {
      void queryClient.invalidateQueries({ queryKey: providersKey });
    }
    seen.current = running;
  }, [queryClient, running]);
}

export function useRemoveKey() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (code: string) =>
      api<unknown>(`/api/providers/${encodeURIComponent(code)}`, { method: "DELETE" }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: providersKey }),
  });
}
