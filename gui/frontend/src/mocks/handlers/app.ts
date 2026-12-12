// The app's own /app routes of the Go side (task G2 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import { appInfo } from "../data/app";
import { noContent } from "./respond";

export const handlers: HttpHandler[] = [
  http.get("/app/info", () => HttpResponse.json(appInfo)),
  http.post("/app/gateway/start", () => noContent()),
  http.post("/app/gateway/stop", () => noContent()),
];
