import { api } from "../../api/client";

/** The Go side opens the URL in the system browser (task G2 owns the route). */
export async function openExternal(url: string): Promise<void> {
  await api<unknown>("/app/open-url", { method: "POST", json: { url } });
}
