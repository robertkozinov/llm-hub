import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { LocalModel, Model, NewLocalModel } from "../../api/types";
import { localModels, models as catalogModels } from "../../mocks/data/models";
import { apiError, list, noContent } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { errorsRu } from "../../i18n/errors.ru";
import { renderApp } from "../../test/render";
import { fullText } from "../../test/text";

const ERROR_TEXT = errorsRu.integrations_error;

/** The row of a model by its name, once the search has answered. */
async function row(name: string) {
  const title = await screen.findByText(name, {}, { timeout: 2000 });
  const li = title.closest("li");
  if (!li) throw new Error(`${name} is not in a row`);
  return within(li);
}

async function search(query: string) {
  await userEvent.type(await screen.findByRole("searchbox", { name: "Поиск моделей" }), query);
}

/** Local models of the core that change as the screen downloads and stops them. */
function localModelsCore(
  initial: LocalModel[],
  progressSteps: number[] = [],
  { deleteGone = false }: { deleteGone?: boolean } = {},
) {
  let models = [...initial];
  const posted: NewLocalModel[] = [];
  const deleted: string[] = [];
  server.use(
    http.get("/api/local-models", () => {
      const step = progressSteps.shift();
      if (step !== undefined) {
        models = models.map((m) => (m.status === "downloading" ? { ...m, progress: step } : m));
      }
      return list(models);
    }),
    http.post("/api/local-models", async ({ request }) => {
      const body = (await request.json()) as NewLocalModel;
      posted.push(body);
      const created: LocalModel = {
        id: 60,
        hf_repo: body.hf_repo,
        quantization: body.quantization ?? null,
        model: `ollama/hf.co/${body.hf_repo}:${body.quantization}`,
        status: "downloading",
        progress: null,
        size_bytes: null,
        error: null,
      };
      models = [...models, created];
      return HttpResponse.json(created, { status: 202 });
    }),
    http.delete("/api/local-models/:id", async ({ params }) => {
      deleted.push(String(params.id));
      await delay(150);
      models = models.filter((m) => String(m.id) !== params.id);
      // The service may have finished removing the model before the core got the request.
      return deleteGone
        ? apiError(404, "local_model_not_found", "local model not found")
        : noContent();
    }),
  );
  return { posted, deleted };
}

describe("Models screen", () => {
  it.each([
    {
      state: "not downloaded",
      name: "Qwen2.5-Coder-7B-Instruct",
      subtitle: `Q4_K_M 4,7 ГБ`,
      role: "button",
      action: "Скачать",
    },
    {
      state: "downloading",
      name: "Qwen2.5-Coder-14B-Instruct",
      subtitle: `Q4_K_M 9,0 ГБ загружено 2,1 из 9,0 ГБ`,
      role: "button",
      action: "Остановить загрузку",
    },
    {
      state: "installed",
      name: "Qwen2.5-Coder-3B-Instruct",
      subtitle: `Q4_K_M 1,9 ГБ контекст 32k`,
      role: "button",
      action: "Установлена",
    },
    {
      state: "too big for the memory",
      name: "Qwen2.5-Coder-32B-Instruct",
      subtitle: `Q4_K_M 19,9 ГБ`,
      role: "note",
      action: "Недостаточно памяти",
    },
  ])("search shows a $state model with «$action»", async ({ name, subtitle, role, action }) => {
    renderApp("/models");
    await search("qwen coder");

    const r = await row(name);
    expect(r.getByText(fullText(subtitle))).toBeVisible();
    expect(r.getByRole(role, { name: action })).toBeVisible();
  });

  it("sends the search once the typing stops", async () => {
    const queries: string[] = [];
    server.use(
      http.get("/api/local-models/search", ({ request }) => {
        queries.push(new URL(request.url).searchParams.get("query") ?? "");
        return list([]);
      }),
    );
    renderApp("/models");
    await screen.findByText(/Результаты поиска на Hugging Face/);

    await search("qwen coder");

    await expect.poll(() => queries, { timeout: 2000 }).toEqual(["", "qwen coder"]);
  });

  it("says how much memory is there for models", async () => {
    renderApp("/models");

    expect(
      await screen.findByText(
        "Доступно для моделей: 18 ГБ объединённой памяти. Модели запускаются через Ollama.",
      ),
    ).toBeVisible();
  });

  it("download starts and the progress ring updates", async () => {
    const core = localModelsCore([], [0.1, 0.1, 0.5]);
    renderApp("/models");
    await search("qwen coder");

    await userEvent.click(
      (await row("Qwen2.5-Coder-7B-Instruct")).getByRole("button", { name: "Скачать" }),
    );

    expect(core.posted).toEqual([
      { hf_repo: "Qwen/Qwen2.5-Coder-7B-Instruct-GGUF", quantization: "Q4_K_M" },
    ]);
    const r = await row("Qwen2.5-Coder-7B-Instruct");
    expect(await r.findByRole("progressbar")).toBeInTheDocument();
    await expect
      .poll(() => r.getByRole("progressbar").getAttribute("aria-valuenow"), { timeout: 4000 })
      .toBe("50");
  });

  it("a finished download shows the context of the new model", async () => {
    const downloading = localModels.find((m) => m.status === "downloading") as LocalModel;
    let polls = 0;
    let ollama: Model[] = [];
    server.use(
      http.get("/api/local-models", () => {
        polls += 1;
        if (polls < 2) return list([downloading]);
        // The core registers the model's context only once the download is over.
        ollama = [{ ...(catalogModels[3] as Model), id: downloading.model }];
        return list([{ ...downloading, status: "ready", progress: 1 }]);
      }),
      http.get("/api/models", () => list(ollama)),
    );
    renderApp("/models");
    await userEvent.click(await screen.findByRole("radio", { name: "Установленные" }));

    const r = await row("Qwen2.5-Coder-14B-Instruct");
    expect(await r.findByText(/контекст 32k/, {}, { timeout: 3000 })).toBeVisible();
  });

  it("stop cancels the download once however fast it is clicked", async () => {
    const core = localModelsCore(localModels);
    renderApp("/models");
    await search("qwen coder");

    const r = await row("Qwen2.5-Coder-14B-Instruct");
    await userEvent.dblClick(r.getByRole("button", { name: "Остановить загрузку" }));

    expect(await r.findByRole("button", { name: "Скачать" })).toBeVisible();
    expect(core.deleted).toEqual(["7"]);
  });

  it("stop of a model the core no longer has is not an error", async () => {
    localModelsCore(localModels, [], { deleteGone: true });
    renderApp("/models");
    await search("qwen coder");

    const r = await row("Qwen2.5-Coder-14B-Instruct");
    await userEvent.click(r.getByRole("button", { name: "Остановить загрузку" }));

    expect(await r.findByRole("button", { name: "Скачать" })).toBeVisible();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("installed view lists local models with their context", async () => {
    renderApp("/models");

    await userEvent.click(await screen.findByRole("radio", { name: "Установленные" }));

    const r = await row("Qwen2.5-Coder-3B-Instruct");
    expect(r.getByText(fullText(`Q4_K_M 1,9 ГБ контекст 32k`))).toBeVisible();
    expect((await row("Qwen2.5-Coder-14B-Instruct")).getByRole("progressbar")).toBeVisible();
  });

  it("installed view deletes a model", async () => {
    const core = localModelsCore(localModels);
    renderApp("/models");
    await userEvent.click(await screen.findByRole("radio", { name: "Установленные" }));

    await userEvent.click(
      (await row("Qwen2.5-Coder-3B-Instruct")).getByRole("button", { name: "Удалить" }),
    );

    await expect.poll(() => screen.queryByText("Qwen2.5-Coder-3B-Instruct")).toBeNull();
    expect(core.deleted).toEqual(["5"]);
  });

  it("integrations service down: banner, and its retry brings the screen back", async () => {
    let down = true;
    server.use(
      http.get("/api/local-models/search", () =>
        down
          ? apiError(503, "integrations_unavailable", "the integrations service is not running")
          : list([]),
      ),
    );
    renderApp("/models");
    const banner = await screen.findByText(
      "Сервис интеграций не запущен. MCP и локальные модели недоступны.",
    );
    expect(banner).toBeVisible();

    down = false;
    await userEvent.click(screen.getByRole("button", { name: "Повторить" }));

    expect(await screen.findByText(/Результаты поиска на Hugging Face/)).toBeVisible();
    expect(screen.queryByText(/Сервис интеграций не запущен/)).not.toBeInTheDocument();
  });

  // Without the list of installed models the catalog cannot tell what is installed: «Скачать»
  // there would offer models that are already on the disk.
  it("installed list failed: its error on both tabs, no downloads in the catalog", async () => {
    server.use(
      http.get("/api/local-models", () =>
        apiError(502, "integrations_error", "the integrations service answered garbage"),
      ),
    );
    renderApp("/models");
    await search("qwen coder");

    const installed = await row("Qwen2.5-Coder-3B-Instruct");
    expect(await screen.findByRole("alert")).toHaveTextContent(ERROR_TEXT);
    expect(installed.queryByRole("button", { name: "Скачать" })).not.toBeInTheDocument();
    expect(
      (await row("Qwen2.5-Coder-7B-Instruct")).queryByRole("button", { name: "Скачать" }),
    ).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("radio", { name: "Установленные" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(ERROR_TEXT);
  });

  it("a failed download is an error line, not the banner", async () => {
    server.use(
      http.post("/api/local-models", () =>
        apiError(503, "integrations_unavailable", "the integrations service is not running"),
      ),
    );
    renderApp("/models");
    await search("qwen coder");

    await userEvent.click(
      (await row("Qwen2.5-Coder-7B-Instruct")).getByRole("button", { name: "Скачать" }),
    );

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Сервис интеграций не запущен. MCP и локальные модели недоступны.",
    );
    expect(screen.getByText("Qwen2.5-Coder-7B-Instruct")).toBeVisible();
  });
});
