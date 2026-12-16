// Request log (task G4 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import { log, logSummary } from "../data/log";
import { list } from "./respond";

const UNIT_MS = { m: 60_000, h: 3_600_000, d: 86_400_000 } as const;

/** `since` of api.md: 90m, 24h, 7d back from now; none — the whole log. */
function sinceMs(since: string | null): number {
  const match = since?.match(/^(\d+)([mhd])$/);
  if (!match) return -Infinity;
  return Date.now() - Number(match[1]) * UNIT_MS[match[2] as keyof typeof UNIT_MS];
}

export const handlers: HttpHandler[] = [
  http.get("/api/log", ({ request }) => {
    const query = new URL(request.url).searchParams;
    const from = sinceMs(query.get("since"));
    const before = Number(query.get("before") ?? Infinity);
    const limit = Number(query.get("limit") ?? 100);
    return list(
      log.filter((e) => e.id < before && new Date(e.created_at).getTime() >= from).slice(0, limit),
    );
  }),
  http.get("/api/log/summary", ({ request }) => {
    const by = new URL(request.url).searchParams.get("by") ?? "model";
    return HttpResponse.json({ by, data: logSummary });
  }),
];
