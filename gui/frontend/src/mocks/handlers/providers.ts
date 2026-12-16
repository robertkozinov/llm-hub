// Providers and their keys (task G2 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type { AddProviderKey } from "../../api/types";
import { providers, status } from "../data/providers";
import { apiError, list, noContent } from "./respond";

export const handlers: HttpHandler[] = [
  http.get("/api/status", () => HttpResponse.json(status)),
  http.get("/api/providers", () => list(providers)),
  http.post("/api/providers", async ({ request }) => {
    const body = (await request.json()) as AddProviderKey;
    if (!body.api_key) return apiError(400, "api_key_required", "api_key is empty", "api_key");
    // A key starting with "bad" plays a key the provider rejects.
    if (body.api_key.startsWith("bad")) {
      return apiError(400, "provider_key_rejected", "the provider rejected the key", "api_key");
    }
    return HttpResponse.json({ code: body.code, models: 12 });
  }),
  http.delete("/api/providers/:code", ({ params }) =>
    providers.some((p) => p.code === params.code)
      ? noContent()
      : apiError(404, "provider_not_found", `unknown provider "${String(params.code)}"`),
  ),
];
