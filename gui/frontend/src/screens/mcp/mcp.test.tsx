import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { McpServer, McpServerPatch, NewMcpServer, ToolPermission } from "../../api/types";
import { catalog, mcpServers, mcpTools, SAMPLE_ENTRIES } from "../../mocks/data/mcp";
import { apiError, list, noContent } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { renderApp } from "../../test/render";
import { fullText } from "../../test/text";

async function row(name: string) {
  const title = await screen.findByText(name, { selector: "span" });
  const li = title.closest("li");
  if (!li) throw new Error(`${name} is not in a row`);
  return within(li);
}

const unavailable = () =>
  apiError(503, "integrations_unavailable", "the integrations service is not running");
const UNAVAILABLE_TEXT = "Сервис интеграций не запущен. MCP и локальные модели недоступны.";

async function rightClick(name: string) {
  await userEvent.pointer({
    keys: "[MouseRight]",
    target: await screen.findByText(name, { selector: "span" }),
  });
}

/** Query strings of the catalog requests that reached the core; the default handler answers. */
function catalogRequests(): string[] {
  const asked: string[] = [];
  server.use(
    http.get("/api/mcp/catalog", ({ request }) => {
      asked.push(new URL(request.url).search);
    }),
  );
  return asked;
}

const searchbox = () => screen.getByRole("searchbox", { name: "Поиск в каталоге" });
const REST_BY_SEARCH = "Остальные серверы — через поиск по названию.";
const MORE_CHARS = "Введите ещё символ.";
const FIRST_100 = `Показаны первые 100 из ${SAMPLE_ENTRIES + 1}, уточните запрос.`;

async function openConnected() {
  renderApp("/mcp");
  await userEvent.click(await screen.findByRole("radio", { name: "Подключённые" }));
}

describe("MCP catalog", () => {
  // The service walks the registry for minutes on its first start; until then the catalog is
  // empty, which is not "nothing found".
  it("an empty catalog says it is loading and is asked again until entries come", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let entries: typeof catalog = [];
      const asked: string[] = [];
      server.use(
        http.get("/api/mcp/catalog", ({ request }) => {
          asked.push(new URL(request.url).search);
          return list(entries.filter((e) => e.is_recommended));
        }),
      );
      renderApp("/mcp");
      expect(
        await screen.findByText(
          "Каталог MCP загружается. При первом запуске это занимает несколько минут.",
        ),
      ).toBeVisible();
      expect(screen.queryByText(/Ничего не найдено/)).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Обновить каталог" })).toBeVisible();

      entries = catalog;
      await vi.advanceTimersByTimeAsync(5_000);
      expect(await screen.findByText("filesystem", { selector: "span" })).toBeVisible();
      expect(screen.queryByText(/Каталог MCP загружается/)).not.toBeInTheDocument();

      const before = asked.length;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(asked).toHaveLength(before);
      expect(new Set(asked)).toEqual(new Set(["?recommended=true"]));
    } finally {
      vi.useRealTimers();
    }
  });

  it("a search without matches says nothing is found", async () => {
    renderApp("/mcp");
    await screen.findByText("filesystem", { selector: "span" });

    await userEvent.type(searchbox(), "нет-такого-сервера");

    expect(await screen.findByText(/Ничего не найдено/)).toBeVisible();
    expect(screen.queryByText(/Каталог MCP загружается/)).not.toBeInTheDocument();
  });

  it.each([
    {
      name: "filesystem",
      subtitle: `Чтение и запись файлов в выбранных папках npm`,
      action: "Подключён",
      search: "",
    },
    {
      name: "fetch",
      subtitle: `Загрузка веб-страниц в виде текста PyPI`,
      action: "Установить",
      search: "",
    },
    {
      name: "remote-example",
      subtitle: `Удалённый сервер HTTP`,
      action: "Подключить",
      search: "remote",
    },
  ])("$name offers «$action»", async ({ name, subtitle, action, search }) => {
    renderApp("/mcp");
    if (search) {
      await screen.findByText("filesystem", { selector: "span" });
      await userEvent.type(searchbox(), search);
    }

    const r = await row(name);
    expect(r.getByText(fullText(subtitle))).toBeVisible();
    expect(r.getByRole("button", { name: action })).toBeVisible();
  });

  // The core holds ~27 thousand entries, ~9 MB: the screen never asks for all of them.
  it("without a search asks only for the recommended entries", async () => {
    const asked = catalogRequests();
    renderApp("/mcp");

    const recommended = await screen.findByRole("list", { name: "Рекомендованные" });
    expect(within(recommended).getAllByRole("listitem")).toHaveLength(4);
    expect(screen.getByText(REST_BY_SEARCH, { exact: false })).toBeVisible();
    expect(screen.queryByRole("list", { name: "Все серверы" })).not.toBeInTheDocument();
    expect(asked).toEqual(["?recommended=true"]);
  });

  it("shows the first 100 matches and asks to narrow the search", async () => {
    renderApp("/mcp");
    await screen.findByText("filesystem", { selector: "span" });

    await userEvent.type(searchbox(), "example");

    const all = await screen.findByRole("list", { name: "Все серверы" });
    expect(within(all).getAllByRole("listitem")).toHaveLength(100);
    // The core puts recommended entries first, then by name: remote-example comes before samples.
    expect(within(all).getAllByRole("listitem")[0]).toHaveTextContent("remote-example");
    expect(screen.getByText(FIRST_100, { exact: false })).toBeVisible();
    expect(screen.queryByText(REST_BY_SEARCH, { exact: false })).not.toBeInTheDocument();
  });

  it("a search of up to 100 matches shows them all, without the note", async () => {
    renderApp("/mcp");
    await screen.findByText("filesystem", { selector: "span" });

    await userEvent.type(searchbox(), "sample-01");

    const all = await screen.findByRole("list", { name: "Все серверы" });
    expect(within(all).getAllByRole("listitem")).toHaveLength(10);
    expect(screen.queryByText(/Показаны первые/)).not.toBeInTheDocument();
  });

  it("a cleared search shows the recommended entries again", async () => {
    renderApp("/mcp");
    await screen.findByText("filesystem", { selector: "span" });
    await userEvent.type(searchbox(), "sample");
    await screen.findByRole("list", { name: "Все серверы" });

    await userEvent.clear(searchbox());

    expect(await screen.findByText(REST_BY_SEARCH, { exact: false })).toBeVisible();
    expect(screen.queryByRole("list", { name: "Все серверы" })).not.toBeInTheDocument();
    expect(
      within(screen.getByRole("list", { name: "Рекомендованные" })).getAllByRole("listitem"),
    ).toHaveLength(4);
  });

  it("a search the core fails on is an error line", async () => {
    server.use(
      http.get("/api/mcp/catalog", ({ request }) =>
        new URL(request.url).searchParams.has("query")
          ? apiError(500, "internal_error", "database is locked")
          : undefined,
      ),
    );
    renderApp("/mcp");
    await screen.findByText("filesystem", { selector: "span" });

    await userEvent.type(searchbox(), "fetch");

    expect(await screen.findByRole("alert")).toHaveTextContent("Внутренняя ошибка шлюза");
  });

  describe("search timing", () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    });
    afterEach(() => {
      vi.useRealTimers();
    });

    /** Records each catalog request, then holds the answer for a while. */
    function slowCatalog(ms: number): string[] {
      const asked: string[] = [];
      server.use(
        http.get("/api/mcp/catalog", async ({ request }) => {
          asked.push(new URL(request.url).search);
          await delay(ms);
        }),
      );
      return asked;
    }

    it("searches the core from the third typed character, asks for one more before", async () => {
      const asked = catalogRequests();
      renderApp("/mcp");
      await screen.findByText("filesystem", { selector: "span" });

      await userEvent.type(searchbox(), "fi");
      await vi.advanceTimersByTimeAsync(1000);
      expect(asked).toEqual(["?recommended=true"]);
      expect(await screen.findByText(MORE_CHARS, { exact: false })).toBeVisible();
      expect(screen.queryByText(REST_BY_SEARCH, { exact: false })).not.toBeInTheDocument();

      await userEvent.type(searchbox(), "l");
      await vi.waitFor(() => expect(asked).toEqual(["?recommended=true", "?query=fil"]));
      expect(await screen.findByText("filesystem", { selector: "span" })).toBeVisible();
    });

    // Nearly every registry name starts with io.github., a search for it is the whole catalog.
    it.each([
      {
        typed: "io.github.modelcontextprotocol/server-fetch",
        query: "?query=modelcontextprotocol%2Fserver-fetch",
      },
      { typed: "IO.GitHub.modelcontextprotocol", query: "?query=modelcontextprotocol" },
      { typed: "io.example/sample", query: "?query=example%2Fsample" },
      { typed: "io.github.", query: null },
      { typed: "io.github.ab", query: null },
    ])("a pasted $typed asks for $query", async ({ typed, query }) => {
      const asked = catalogRequests();
      renderApp("/mcp");
      await screen.findByText("filesystem", { selector: "span" });

      await userEvent.click(searchbox());
      await userEvent.paste(typed);

      if (query) {
        await vi.waitFor(() => expect(asked).toEqual(["?recommended=true", query]));
      } else {
        await vi.advanceTimersByTimeAsync(1000);
        expect(asked).toEqual(["?recommended=true"]);
        expect(await screen.findByText(MORE_CHARS, { exact: false })).toBeVisible();
      }
    });

    it("keeps the old matches on screen while the new search is answered", async () => {
      renderApp("/mcp");
      await screen.findByText("filesystem", { selector: "span" });
      await userEvent.type(searchbox(), "sample");
      await screen.findByText("sample-100", { selector: "span" });
      const asked = slowCatalog(2000);

      await userEvent.type(searchbox(), "-00");
      await vi.waitFor(() => expect(asked).toEqual(["?query=sample-00"]));
      expect(screen.getByText("sample-100", { selector: "span" })).toBeVisible();

      await vi.advanceTimersByTimeAsync(2000);
      expect(screen.queryByText("sample-100", { selector: "span" })).not.toBeInTheDocument();
    });

    // The old answer was empty; until the new one comes it says nothing about the new search.
    it("an empty old answer is not «nothing found» while the next search is answered", async () => {
      renderApp("/mcp");
      await screen.findByText("filesystem", { selector: "span" });
      await userEvent.type(searchbox(), "нет-такого-сервера");
      expect(await screen.findByText(/Ничего не найдено/)).toBeVisible();
      const asked = slowCatalog(2000);

      await userEvent.clear(searchbox());
      await userEvent.type(searchbox(), "fetch");
      await vi.waitFor(() => expect(asked).toEqual(["?query=fetch"]));
      expect(screen.queryByText(/Ничего не найдено/)).not.toBeInTheDocument();
      expect(screen.queryByText(/Каталог MCP загружается/)).not.toBeInTheDocument();

      await vi.advanceTimersByTimeAsync(2000);
      expect(await screen.findByText("fetch", { selector: "span" })).toBeVisible();
    });

    it("refreshing during a search asks the core for the search again, not the whole catalog", async () => {
      let refreshed = 0;
      server.use(
        http.post("/api/mcp/catalog/refresh", () => {
          refreshed += 1;
          return new HttpResponse(null, { status: 202 });
        }),
      );
      const asked = catalogRequests();
      renderApp("/mcp");
      await screen.findByText("filesystem", { selector: "span" });
      await userEvent.type(searchbox(), "fetch");
      await vi.waitFor(() => expect(asked).toEqual(["?recommended=true", "?query=fetch"]));

      await userEvent.click(screen.getByRole("button", { name: "Обновить каталог" }));

      // The core is asked again only after the service had time to send the new catalog.
      await vi.waitFor(
        () => expect(asked).toEqual(["?recommended=true", "?query=fetch", "?query=fetch"]),
        { timeout: 5000 },
      );
      expect(refreshed).toBe(1);
    });
  });

  it.each(["my_fetch", "-fetch", "a".repeat(33)])(
    "install refuses the server name %s",
    async (name) => {
      const posted: NewMcpServer[] = [];
      server.use(
        http.post("/api/mcp/servers", async ({ request }) => {
          posted.push((await request.json()) as NewMcpServer);
          return HttpResponse.json({}, { status: 201 });
        }),
      );
      renderApp("/mcp");
      await userEvent.click((await row("fetch")).getByRole("button", { name: "Установить" }));
      const sheet = within(await screen.findByRole("dialog"));

      await userEvent.clear(sheet.getByLabelText("Имя сервера"));
      await userEvent.type(sheet.getByLabelText("Имя сервера"), name);

      expect(sheet.getByText(/Латиница, цифры и «-»/)).toBeVisible();
      expect(sheet.getByRole("button", { name: "Установить" })).toBeDisabled();
      expect(posted).toEqual([]);
    },
  );

  it("install sends the name, the entry and the env typed by the user", async () => {
    const posted: NewMcpServer[] = [];
    server.use(
      http.post("/api/mcp/servers", async ({ request }) => {
        const body = (await request.json()) as NewMcpServer;
        posted.push(body);
        const created: McpServer = {
          name: body.name,
          catalog_entry: "io.github.modelcontextprotocol/server-fetch",
          transport: "stdio",
          command_or_url: "uvx mcp-server-fetch==0.6.3",
          enabled: true,
          status: "stopped",
          last_error: null,
          tools: 0,
        };
        return HttpResponse.json(created, { status: 201 });
      }),
    );
    renderApp("/mcp");
    await userEvent.click((await row("fetch")).getByRole("button", { name: "Установить" }));
    const sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByLabelText("Имя сервера")).toHaveValue("fetch");

    await userEvent.clear(sheet.getByLabelText("Имя сервера"));
    await userEvent.type(sheet.getByLabelText("Имя сервера"), "web-fetch");
    await userEvent.click(sheet.getByRole("button", { name: "Добавить переменную" }));
    await userEvent.type(sheet.getByLabelText("Переменная 1"), "USER_AGENT");
    await userEvent.type(sheet.getByLabelText("Значение 1"), "llmhub");
    await userEvent.click(sheet.getByRole("button", { name: "Установить" }));

    expect(await screen.findByRole("radio", { name: "Подключённые" })).toBeChecked();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(posted).toEqual([
      {
        name: "web-fetch",
        catalog_entry: "io.github.modelcontextprotocol/server-fetch",
        env: { USER_AGENT: "llmhub" },
      },
    ]);
  });

  it("install shows the core's error in the sheet", async () => {
    renderApp("/mcp");
    await userEvent.click((await row("fetch")).getByRole("button", { name: "Установить" }));
    const sheet = within(await screen.findByRole("dialog"));

    await userEvent.clear(sheet.getByLabelText("Имя сервера"));
    await userEvent.type(sheet.getByLabelText("Имя сервера"), "github");
    await userEvent.click(sheet.getByRole("button", { name: "Установить" }));

    expect(await sheet.findByText("MCP-сервер с таким именем уже есть.")).toBeVisible();
  });
});

describe("MCP connected servers", () => {
  it.each([
    { name: "filesystem", subtitle: `stdio 6 инструментов` },
    { name: "github", subtitle: `stdio 14 инструментов` },
    { name: "fetch", subtitle: `http выключен` },
  ])("$name shows «$subtitle»", async ({ name, subtitle }) => {
    await openConnected();

    expect((await row(name)).getByText(fullText(subtitle))).toBeVisible();
  });

  it("server error shows retry and retry calls sync", async () => {
    const synced: string[] = [];
    server.use(
      http.post("/api/mcp/servers/:name/sync", ({ params }) => {
        synced.push(String(params.name));
        const postgres = mcpServers.find((s) => s.name === "postgres") as McpServer;
        return HttpResponse.json({ ...postgres, status: "running", last_error: null, tools: 3 });
      }),
    );
    await openConnected();
    const r = await row("postgres");
    expect(r.getByText("Не удалось подключиться: connection refused")).toBeVisible();

    await userEvent.click(r.getByRole("button", { name: "Повторить" }));

    expect(await r.findByText(fullText(`stdio 3 инструмента`))).toBeVisible();
    expect(synced).toEqual(["postgres"]);
  });

  it("toggle disables the server", async () => {
    const patches: McpServerPatch[] = [];
    server.use(
      http.patch("/api/mcp/servers/:name", async ({ request }) => {
        const patch = (await request.json()) as McpServerPatch;
        patches.push(patch);
        const fs = mcpServers.find((s) => s.name === "filesystem") as McpServer;
        return HttpResponse.json({ ...fs, enabled: false, status: "stopped" });
      }),
    );
    await openConnected();
    const r = await row("filesystem");

    await userEvent.click(r.getByRole("switch", { name: "filesystem" }));

    expect(await r.findByText(fullText(`stdio выключен`))).toBeVisible();
    expect(r.getByRole("switch", { name: "filesystem" })).not.toBeChecked();
    expect(patches).toEqual([{ enabled: false }]);
  });

  it("changes a tool's permission, one change at a time", async () => {
    const patched: { tool: string; permission: ToolPermission }[] = [];
    server.use(
      http.patch("/api/mcp/servers/filesystem/tools/:tool", async ({ params, request }) => {
        const { permission } = (await request.json()) as { permission: ToolPermission };
        patched.push({ tool: String(params.tool), permission });
        await delay(150);
        const tool = mcpTools.filesystem?.find((t) => t.name === params.tool);
        return HttpResponse.json({ ...tool, permission });
      }),
    );
    await openConnected();
    await userEvent.click(await screen.findByText("filesystem", { selector: "span" }));
    const tools = within(await screen.findByRole("list", { name: "Инструменты filesystem" }));

    await userEvent.click(await tools.findByRole("button", { name: "write_file" }));
    expect(tools.getByRole("radio", { name: "Спрашивать" })).toBeChecked();
    await userEvent.click(tools.getByRole("radio", { name: "Разрешать" }));
    expect(tools.getByRole("radio", { name: "Запрещать" })).toBeDisabled();

    await waitFor(() => expect(tools.getByRole("radio", { name: "Разрешать" })).toBeChecked());
    expect(tools.getByRole("radio", { name: "Запрещать" })).toBeEnabled();
    expect(patched).toEqual([{ tool: "write_file", permission: "allow" }]);
  });

  it("delete asks first, then removes the server", async () => {
    let servers = [...mcpServers];
    const deleted: string[] = [];
    server.use(
      http.get("/api/mcp/servers", () => list(servers)),
      http.delete("/api/mcp/servers/:name", ({ params }) => {
        deleted.push(String(params.name));
        servers = servers.filter((s) => s.name !== params.name);
        return noContent();
      }),
    );
    await openConnected();

    await rightClick("github");
    await userEvent.click(await screen.findByRole("menuitem", { name: "Удалить" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Удалить github?" }));
    expect(sheet.getByText(/Keychain/)).toBeVisible();
    expect(deleted).toEqual([]);
    await userEvent.click(sheet.getByRole("button", { name: "Удалить" }));

    await expect.poll(() => screen.queryByText("github", { selector: "span" })).toBeNull();
    expect(deleted).toEqual(["github"]);
  });

  it("edit without pairs sends nothing", async () => {
    const patches: McpServerPatch[] = [];
    server.use(
      http.patch("/api/mcp/servers/:name", async ({ request }) => {
        patches.push((await request.json()) as McpServerPatch);
        return HttpResponse.json(mcpServers[1]);
      }),
    );
    await openConnected();

    await rightClick("github");
    await userEvent.click(await screen.findByRole("menuitem", { name: "Изменить" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Изменить github" }));
    await userEvent.click(sheet.getByRole("button", { name: "Добавить переменную" }));

    expect(sheet.getByRole("button", { name: "Сохранить" })).toBeDisabled();
    await userEvent.keyboard("{Enter}");
    expect(patches).toEqual([]);
  });

  it("edit replaces the env with the typed pairs", async () => {
    const patches: McpServerPatch[] = [];
    server.use(
      http.patch("/api/mcp/servers/:name", async ({ request }) => {
        patches.push((await request.json()) as McpServerPatch);
        return HttpResponse.json({ ...mcpServers[1], status: "stopped" });
      }),
    );
    await openConnected();

    await rightClick("github");
    await userEvent.click(await screen.findByRole("menuitem", { name: "Изменить" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Изменить github" }));
    await userEvent.click(sheet.getByRole("button", { name: "Добавить переменную" }));
    await userEvent.type(sheet.getByLabelText("Переменная 1"), "GITHUB_TOKEN");
    await userEvent.type(sheet.getByLabelText("Значение 1"), "ghp_new");
    await userEvent.click(sheet.getByRole("button", { name: "Сохранить" }));

    await expect.poll(() => screen.queryByRole("dialog")).toBeNull();
    expect(patches).toEqual([{ env: { GITHUB_TOKEN: "ghp_new" } }]);
  });

  it("+ adds a server by hand", async () => {
    const posted: NewMcpServer[] = [];
    server.use(
      http.post("/api/mcp/servers", async ({ request }) => {
        const body = (await request.json()) as NewMcpServer;
        posted.push(body);
        return HttpResponse.json(
          {
            name: body.name,
            catalog_entry: null,
            transport: "http",
            command_or_url: "https://mcp.example.com/mcp",
            enabled: true,
            status: "stopped",
            last_error: null,
            tools: 0,
          } satisfies McpServer,
          { status: 201 },
        );
      }),
    );
    await openConnected();

    await userEvent.click(screen.getByRole("button", { name: "Добавить сервер" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Новый MCP-сервер" }));
    await userEvent.type(sheet.getByLabelText("Имя сервера"), "docs");
    await userEvent.click(sheet.getByRole("radio", { name: "HTTP" }));
    await userEvent.type(sheet.getByLabelText("URL"), "https://mcp.example.com/mcp");
    await userEvent.click(sheet.getByRole("button", { name: "Добавить" }));

    expect(await screen.findByText(fullText(`http подключение…`))).toBeVisible();
    expect(posted).toEqual([
      { name: "docs", transport: "http", command_or_url: "https://mcp.example.com/mcp" },
    ]);
  });

  it("a server added here counts in the new chat's summary", async () => {
    let servers = [...mcpServers];
    server.use(
      http.get("/api/mcp/servers", () => list(servers)),
      http.post("/api/mcp/servers", async ({ request }) => {
        const body = (await request.json()) as NewMcpServer & { command_or_url: string };
        const created: McpServer = {
          name: body.name,
          catalog_entry: null,
          transport: "stdio",
          command_or_url: body.command_or_url,
          enabled: true,
          status: "stopped",
          last_error: null,
          tools: 0,
        };
        servers = [...servers, created];
        return HttpResponse.json(created, { status: 201 });
      }),
    );
    await openConnected();

    await userEvent.click(screen.getByRole("button", { name: "Добавить сервер" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Новый MCP-сервер" }));
    await userEvent.type(sheet.getByLabelText("Имя сервера"), "docs");
    await userEvent.type(sheet.getByLabelText("Команда"), "npx -y docs-mcp");
    await userEvent.click(sheet.getByRole("button", { name: "Добавить" }));
    await screen.findByText("docs", { selector: "span" });
    await userEvent.click(screen.getByRole("link", { name: "Новый чат" }));

    expect(
      await screen.findByText("2 провайдера, 3 локальные модели, 3 MCP-сервера"),
    ).toBeVisible();
  });

  it("polls the list after a change only until the server is up", async () => {
    let fetchServer = mcpServers.find((s) => s.name === "fetch") as McpServer;
    let gets = 0;
    server.use(
      http.get("/api/mcp/servers", () => {
        gets += 1;
        const others = mcpServers.filter((s) => s.name !== "fetch");
        const answer = list([...others, fetchServer]);
        if (fetchServer.enabled) fetchServer = { ...fetchServer, status: "running" };
        return answer;
      }),
      http.patch("/api/mcp/servers/fetch", () => {
        fetchServer = { ...fetchServer, enabled: true, status: "stopped" };
        return HttpResponse.json(fetchServer);
      }),
    );
    await openConnected();
    const r = await row("fetch");

    await userEvent.click(r.getByRole("switch", { name: "fetch" }));
    expect(await r.findByText(fullText(`http 1 инструмент`), {}, { timeout: 3000 })).toBeVisible();
    const afterUp = gets;
    await new Promise((resolve) => setTimeout(resolve, 2200));

    expect(gets).toBe(afterUp);
  });

  it("a failed retry is an error line, not the banner", async () => {
    server.use(http.post("/api/mcp/servers/:name/sync", unavailable));
    await openConnected();

    await userEvent.click((await row("postgres")).getByRole("button", { name: "Повторить" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(UNAVAILABLE_TEXT);
    expect(screen.getByText("filesystem", { selector: "span" })).toBeVisible();
  });

  it("integrations service down: banner, and its retry brings the screen back", async () => {
    let down = true;
    server.use(http.get("/api/mcp/catalog", () => (down ? unavailable() : list([]))));
    renderApp("/mcp");
    expect(await screen.findByText(UNAVAILABLE_TEXT)).toBeVisible();

    down = false;
    await userEvent.click(screen.getByRole("button", { name: "Повторить" }));

    expect(await screen.findByRole("button", { name: "Обновить каталог" })).toBeVisible();
    expect(screen.queryByText(UNAVAILABLE_TEXT)).not.toBeInTheDocument();
  });

  it.each([
    { where: "an empty catalog", catalogData: [] },
    { where: "the catalog's footer", catalogData: catalog },
  ])("refreshes the catalog from $where", async ({ catalogData }) => {
    let refreshed = 0;
    server.use(
      http.post("/api/mcp/catalog/refresh", () => {
        refreshed += 1;
        return new HttpResponse(null, { status: 202 });
      }),
      http.get("/api/mcp/catalog", () => list(catalogData)),
    );
    renderApp("/mcp");

    await userEvent.click(await screen.findByRole("button", { name: "Обновить каталог" }));

    await expect.poll(() => refreshed).toBe(1);
  });
});
