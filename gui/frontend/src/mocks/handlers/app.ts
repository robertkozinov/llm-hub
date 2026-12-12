// The app's own /app routes of the Go side (task G2 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import { appInfo } from "../data/app";
import { apiError, noContent } from "./respond";

export const handlers: HttpHandler[] = [
  http.get("/app/info", () => HttpResponse.json(appInfo)),
  http.post("/app/gateway/start", () => noContent()),
  http.post("/app/gateway/stop", () => noContent()),
  // The mock opens nothing; like the Go side, it takes only web addresses.
  http.post("/app/open-url", async ({ request }) => {
    const { url } = (await request.json()) as { url?: string };
    return /^https?:\/\/[^/]/i.test(url ?? "")
      ? noContent()
      : apiError(400, "invalid_parameter", "url must be an absolute http or https address", "url");
  }),
];
