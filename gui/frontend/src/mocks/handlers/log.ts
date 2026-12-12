// Request log (task G4 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import { log, logSummary } from "../data/log";
import { list } from "./respond";

export const handlers: HttpHandler[] = [
  http.get("/api/log", ({ request }) => {
    const before = Number(new URL(request.url).searchParams.get("before") ?? Infinity);
    return list(log.filter((e) => e.id < before));
  }),
  http.get("/api/log/summary", ({ request }) => {
    const by = new URL(request.url).searchParams.get("by") ?? "model";
    return HttpResponse.json({ by, data: logSummary });
  }),
];
