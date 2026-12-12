// /app routes, answered by the app's Go side rather than the core.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { api } from "./client";

export interface AppInfo {
  mode: "desktop" | "web";
  /** The Mac's unified memory; local models above 3/4 of it are marked. */
  memory_bytes: number;
  gateway: { running: boolean; port: number | null };
  /** false — llmhub is neither next to the app nor in PATH. */
  llmhub_found: boolean;
}

export const appInfoKey = ["app", "info"] as const;

/** As often as the menu bar checks serve (internal/tray). */
const GATEWAY_POLL_MS = 3000;

export function useAppInfo() {
  return useQuery({ queryKey: appInfoKey, queryFn: () => api<AppInfo>("/app/info") });
}

/**
 * Watches the gateway for the whole window: it may be started from the menu bar, the CLI or
 * the switch. While serve is down every list of the core answers core_not_running; when it
 * comes up, everything is asked again, so the open screen recovers without leaving it.
 */
export function useFollowGateway() {
  const queryClient = useQueryClient();
  const info = useQuery({
    queryKey: appInfoKey,
    queryFn: () => api<AppInfo>("/app/info"),
    refetchInterval: GATEWAY_POLL_MS,
  });
  const running = info.data?.gateway.running;
  // Only a change counts: on the first answer the screens are loading already.
  const seen = useRef(running);
  useEffect(() => {
    if (running === undefined) return;
    if (seen.current === false && running) void queryClient.invalidateQueries();
    seen.current = running;
  }, [queryClient, running]);
  return info;
}

export async function startGateway(): Promise<void> {
  await api<unknown>("/app/gateway/start", { method: "POST", json: {} });
}

export async function stopGateway(): Promise<void> {
  await api<unknown>("/app/gateway/stop", { method: "POST", json: {} });
}

/** The Go side opens the address in the system browser: the window never navigates away. */
export async function openUrl(url: string): Promise<void> {
  await api<unknown>("/app/open-url", { method: "POST", json: { url } });
}

/** Switches the gateway and refreshes the app info, whichever way it went. */
export function useGatewaySwitch() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (on: boolean) => (on ? startGateway() : stopGateway()),
    onSettled: () => queryClient.invalidateQueries({ queryKey: appInfoKey }),
  });
}
