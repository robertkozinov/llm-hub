// Models and local models (task G3 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type { NewLocalModel } from "../../api/types";
import { localModels, models, searchHits } from "../data/models";
import { apiError, list, noContent } from "./respond";

export const handlers: HttpHandler[] = [
  http.get("/api/models", ({ request }) => {
    const provider = new URL(request.url).searchParams.get("provider");
    return list(provider ? models.filter((m) => m.provider === provider) : models);
  }),
  http.post("/api/models/sync", () =>
    HttpResponse.json({
      catalog: { updated: true },
      providers: [
        { code: "openai", models: 24 },
        { code: "anthropic", models: 9 },
      ],
    }),
  ),
  http.get("/api/local-models", () => list(localModels)),
  http.get("/api/local-models/search", ({ request }) => {
    const query = (new URL(request.url).searchParams.get("query") ?? "").toLowerCase();
    const words = query.split(/\s+/).filter(Boolean);
    return list(searchHits.filter((h) => words.every((w) => h.hf_repo.toLowerCase().includes(w))));
  }),
  http.post("/api/local-models", async ({ request }) => {
    const body = (await request.json()) as NewLocalModel;
    if (!/^[^/\s]+\/[^/\s]+$/.test(body.hf_repo)) {
      return apiError(400, "invalid_parameter", "hf_repo is not org/name", "hf_repo");
    }
    const name = `hf.co/${body.hf_repo}${body.quantization ? `:${body.quantization}` : ""}`;
    return HttpResponse.json(
      {
        id: 50,
        hf_repo: body.hf_repo,
        quantization: body.quantization ?? null,
        model: `ollama/${name}`,
        status: "downloading",
        progress: null,
        size_bytes: null,
        error: null,
      },
      { status: 202 },
    );
  }),
  http.delete("/api/local-models/:id", ({ params }) =>
    localModels.some((m) => String(m.id) === params.id)
      ? noContent()
      : apiError(404, "local_model_not_found", "local model not found"),
  ),
];
