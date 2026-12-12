// /app routes, answered by the app's Go side rather than the core.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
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

export function useAppInfo() {
  return useQuery({ queryKey: appInfoKey, queryFn: () => api<AppInfo>("/app/info") });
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
