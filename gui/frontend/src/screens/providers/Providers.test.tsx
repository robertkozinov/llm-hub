import { screen, waitFor, waitForElementToBeRemoved, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AppInfo } from "../../api/app";
import type { Provider } from "../../api/types";
import { appInfo } from "../../mocks/data/app";
import { providers } from "../../mocks/data/providers";
import { apiError, list, noContent } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { renderApp } from "../../test/render";
import { fullText } from "../../test/text";

// Listeners outlive server.resetHandlers of the shared setup.
afterEach(() => server.events.removeAllListeners());

const gemini = providers.find((p) => p.code === "google") as Provider;

/** Requests that reached the mock core, as "METHOD path" and the JSON body. */
function recordRequests() {
  const seen: { call: string; body: unknown }[] = [];
  server.events.on("request:start", async ({ request }) => {
    const body = request.method === "GET" ? undefined : await request.clone().text();
    seen.push({
      call: `${request.method} ${new URL(request.url).pathname}`,
      body: body ? JSON.parse(body) : undefined,
    });
  });
  return seen;
}

function withAppInfo(change: Partial<AppInfo>) {
  server.use(http.get("/app/info", () => HttpResponse.json({ ...appInfo, ...change })));
}

async function providerRow(name: string) {
  return (await screen.findByText(name)).closest("li") as HTMLElement;
}

describe("Providers", () => {
  it.each([
    { key: "set", shows: "24 модели", hides: "Добавить ключ…" },
    { key: "missing", shows: "Добавить ключ…", hides: "24 модели" },
    { key: "not_needed", shows: "api.example.com", hides: "Добавить ключ…" },
    { key: "unavailable", shows: "Ключ недоступен", hides: "Добавить ключ…" },
  ] as const)("providers list renders key state $key", async ({ key, shows, hides }) => {
    const provider: Provider = {
      code: "acme",
      name: "Acme",
      kind: "cloud",
      base_url: "https://api.example.com/v1",
      builtin: false,
      key,
      models: 24,
    };
    server.use(http.get("/api/providers", () => list([provider])));

    renderApp("/providers");

    const row = await providerRow("Acme");
    expect(within(row).getByText(shows)).toBeVisible();
    expect(within(row).queryByText(hides)).not.toBeInTheDocument();
  });

  it("groups cloud and local providers as on figure 9", async () => {
    renderApp("/providers");

    const cloud = await screen.findByRole("list", { name: "Облачные" });
    const local = screen.getByRole("list", { name: "Локальные" });
    expect(
      within(cloud)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      expect.stringContaining("OpenAI"),
      expect.stringContaining("Anthropic"),
      expect.stringContaining("Google Gemini"),
    ]);
    expect(within(local).getByText("Ollama")).toBeVisible();
    expect(within(local).getByText("127.0.0.1:11434")).toBeVisible();
    expect(within(local).getByText(fullText("127.0.0.1:11434 3 модели"))).toBeVisible();
    expect(within(cloud).getByText("9 моделей")).toBeVisible();
  });

  it("add key success closes sheet and refreshes list", async () => {
    const seen = recordRequests();
    let saved = false;
    server.use(
      http.post("/api/providers", () => {
        saved = true;
        return HttpResponse.json({ code: "google", models: 12 });
      }),
      http.get("/api/providers", () =>
        list(providers.map((p) => (p === gemini && saved ? { ...p, key: "set", models: 12 } : p))),
      ),
    );
    renderApp("/providers");

    await userEvent.click(
      within(await providerRow("Google Gemini")).getByRole("button", { name: "Добавить ключ…" }),
    );
    const sheet = screen.getByRole("dialog", { name: "Добавить ключ Google Gemini" });
    await userEvent.type(within(sheet).getByLabelText("Ключ API"), "AIzaSyA-test-key");
    await userEvent.click(within(sheet).getByRole("button", { name: "Добавить" }));

    expect(await within(sheet).findByText("Ключ действителен, доступно 12 моделей")).toBeVisible();
    await waitForElementToBeRemoved(() => screen.queryByRole("dialog"), { timeout: 3000 });
    expect(within(await providerRow("Google Gemini")).getByText("12 моделей")).toBeVisible();
    expect(seen.find((r) => r.call === "POST /api/providers")?.body).toEqual({
      code: "google",
      api_key: "AIzaSyA-test-key",
    });
  });

  it.each([
    { outcome: "accepted", key: "AIzaSyA-kept-nowhere" },
    { outcome: "rejected", key: "bad-kept-nowhere" },
  ])("the cache does not keep a key the core $outcome", async ({ key }) => {
    const { queryClient } = renderApp("/providers");
    const cached = () =>
      JSON.stringify(
        queryClient
          .getMutationCache()
          .getAll()
          .map((m) => m.state.variables),
      );

    await userEvent.click(
      within(await providerRow("Google Gemini")).getByRole("button", { name: "Добавить ключ…" }),
    );
    const sheet = screen.getByRole("dialog");
    await userEvent.type(within(sheet).getByLabelText("Ключ API"), key);
    await userEvent.click(within(sheet).getByRole("button", { name: "Добавить" }));
    await within(sheet).findByText(/Ключ действителен|Провайдер не принял ключ/);

    expect(cached()).not.toContain(key);
    await userEvent.click(within(sheet).getByRole("button", { name: "Отменить" }));
    expect(cached()).not.toContain(key);
  });

  it("add key rejected shows error in sheet", async () => {
    renderApp("/providers");

    await userEvent.click(
      within(await providerRow("Google Gemini")).getByRole("button", { name: "Добавить ключ…" }),
    );
    const sheet = screen.getByRole("dialog", { name: "Добавить ключ Google Gemini" });
    // The mock core rejects keys starting with "bad".
    await userEvent.type(within(sheet).getByLabelText("Ключ API"), "bad-key");
    await userEvent.click(within(sheet).getByRole("button", { name: "Добавить" }));

    expect(await within(sheet).findByText("Провайдер не принял ключ.")).toBeVisible();
    expect(screen.getByRole("dialog")).toBeVisible();
    expect(within(sheet).getByRole("button", { name: "Добавить" })).toBeEnabled();
  });

  it("the key field shows only the start of the key", async () => {
    renderApp("/providers");

    await userEvent.click(
      within(await providerRow("Google Gemini")).getByRole("button", { name: "Добавить ключ…" }),
    );
    const field = screen.getByLabelText("Ключ API");
    await userEvent.type(field, "AIzaSyA-secret");

    expect(field).toHaveAttribute("type", "password");
    expect(screen.getByTestId("key-mask")).toHaveTextContent(/^AIza•{10}$/);
  });

  it("adds a provider of one's own with its address", async () => {
    const seen = recordRequests();
    renderApp("/providers");

    await userEvent.click(await screen.findByRole("button", { name: "Добавить провайдера" }));
    const sheet = screen.getByRole("dialog", { name: "Добавить провайдера" });
    await userEvent.type(within(sheet).getByLabelText("Код"), "openrouter");
    await userEvent.type(within(sheet).getByLabelText("Адрес API"), "https://openrouter.ai/api/v1");
    await userEvent.type(within(sheet).getByLabelText("Ключ API"), "sk-or-1");
    await userEvent.click(within(sheet).getByRole("button", { name: "Добавить" }));

    expect(await within(sheet).findByText(/Ключ действителен/)).toBeVisible();
    expect(seen.find((r) => r.call === "POST /api/providers")?.body).toEqual({
      code: "openrouter",
      base_url: "https://openrouter.ai/api/v1",
      api_key: "sk-or-1",
    });
  });

  it("removes a key from the context menu after confirmation", async () => {
    const seen = recordRequests();
    let removed = false;
    server.use(
      http.delete("/api/providers/:code", () => {
        removed = true;
        return noContent();
      }),
      http.get("/api/providers", () =>
        list(providers.map((p) => (p.code === "openai" && removed ? { ...p, key: "missing" } : p))),
      ),
    );
    renderApp("/providers");

    await userEvent.pointer({ keys: "[MouseRight]", target: await providerRow("OpenAI") });
    await userEvent.click(screen.getByRole("menuitem", { name: "Удалить ключ…" }));
    const confirm = screen.getByRole("dialog", { name: "Удалить ключ OpenAI?" });
    await userEvent.click(within(confirm).getByRole("button", { name: "Удалить" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(
      within(await providerRow("OpenAI")).getByRole("button", { name: "Добавить ключ…" }),
    ).toBeVisible();
    expect(seen.map((r) => r.call)).toContain("DELETE /api/providers/openai");
  });

  it("has no key actions for a local provider", async () => {
    renderApp("/providers");

    await userEvent.pointer({ keys: "[MouseRight]", target: await providerRow("Ollama") });

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("shows the core's error instead of the lists when serve is not running", async () => {
    server.use(
      http.get("/api/providers", () => apiError(503, "core_not_running", "serve is not running")),
    );
    withAppInfo({ gateway: { running: false, port: null } });

    renderApp("/providers");

    expect(await screen.findByText("Шлюз llmhub не запущен.")).toBeVisible();
    expect(screen.getByText("Остановлен")).toBeVisible();
    expect(screen.queryByRole("list", { name: "Облачные" })).not.toBeInTheDocument();
  });
});

describe("Gateway", () => {
  it("shows status and address of a running gateway", async () => {
    renderApp("/providers");

    expect(
      await screen.findByText("Работает на 127.0.0.1:4000, OpenAI-совместимый API"),
    ).toBeVisible();
  });

  it("follows the gateway switched from the menu or the CLI", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let running = false;
      server.use(
        http.get("/app/info", () =>
          HttpResponse.json({ ...appInfo, gateway: { running, port: running ? 4000 : null } }),
        ),
        http.get("/api/providers", () =>
          running ? list(providers) : apiError(503, "core_not_running", "serve is not running"),
        ),
      );
      renderApp("/providers");
      // The switch appears with the app's answer: before it the card shows «Остановлен» too.
      expect(await screen.findByRole("switch", { name: "Шлюз" })).toHaveAttribute(
        "aria-checked",
        "false",
      );
      expect(await screen.findByText("Шлюз llmhub не запущен.")).toBeVisible();

      running = true;
      await vi.advanceTimersByTimeAsync(3000);

      expect(
        await screen.findByText("Работает на 127.0.0.1:4000, OpenAI-совместимый API"),
      ).toBeVisible();
      expect(await screen.findByRole("list", { name: "Облачные" })).toBeVisible();
    } finally {
      vi.useRealTimers();
    }
  });

  it("copies the address for other programs", async () => {
    const user = userEvent.setup();
    renderApp("/providers");

    await user.click(await screen.findByRole("button", { name: "Скопировать адрес" }));

    expect(await navigator.clipboard.readText()).toBe("http://127.0.0.1:4000/v1");
    expect(await screen.findByRole("button", { name: "Скопировано" })).toBeVisible();
  });

  it.each([
    { running: true, call: "POST /app/gateway/stop" },
    { running: false, call: "POST /app/gateway/start" },
  ])("gateway toggle calls app api (running: $running)", async ({ running, call }) => {
    const seen = recordRequests();
    withAppInfo({ gateway: { running, port: running ? 4000 : null } });
    renderApp("/providers");

    const toggle = await screen.findByRole("switch", { name: "Шлюз" });
    expect(toggle).toHaveAttribute("aria-checked", String(running));
    await userEvent.click(toggle);

    await waitFor(() => expect(seen.map((r) => r.call)).toContain(call));
  });

  it("shows why the gateway did not start", async () => {
    withAppInfo({ gateway: { running: false, port: null } });
    server.use(
      http.post("/app/gateway/start", () =>
        apiError(502, "gateway_start_failed", "llmhub serve exited: exit status 1"),
      ),
    );
    renderApp("/providers");

    await userEvent.click(await screen.findByRole("switch", { name: "Шлюз" }));

    expect(await screen.findByText("Не удалось запустить шлюз llmhub.")).toBeVisible();
  });

  it("web mode hides toggle", async () => {
    withAppInfo({ mode: "web" });

    renderApp("/providers");

    expect(
      await screen.findByText("Работает на 127.0.0.1:4000, OpenAI-совместимый API"),
    ).toBeVisible();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  });
});

describe("llmhub not installed", () => {
  it("shows how to install it instead of the screen", async () => {
    withAppInfo({ llmhub_found: false, gateway: { running: false, port: null } });

    renderApp("/providers");

    expect(
      await screen.findByRole("heading", { name: "Не найдена программа llmhub" }),
    ).toBeVisible();
    expect(
      screen.getByText("cd core && go build -o ~/.local/bin/llmhub ./cmd/llmhub"),
    ).toBeVisible();
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  });
});
