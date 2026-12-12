import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { ChatEvent, McpServer } from "../../api/types";
import { errorsRu } from "../../i18n/errors.ru";
import { createChatCore } from "../../mocks/handlers/chat";
import { mcpServers } from "../../mocks/data/mcp";
import { apiError, list } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { renderApp } from "../../test/render";
import { fullText } from "../../test/text";

const MESSAGES = "/api/conversations/:id/messages";

/** A stream the test feeds by hand: events now, more later, then the end or a cut. */
function openStream(first: ChatEvent[] = []) {
  const encoder = new TextEncoder();
  let feed!: ReadableStreamDefaultController<Uint8Array>;
  const state = { cancelled: false };
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      feed = controller;
      for (const e of first) controller.enqueue(encoder.encode(`data: ${JSON.stringify(e)}\n`));
    },
    cancel() {
      state.cancelled = true;
    },
  });
  return {
    state,
    response: () => new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } }),
    push: (...events: ChatEvent[]) => {
      for (const e of events) feed.enqueue(encoder.encode(`data: ${JSON.stringify(e)}\n`));
    },
    close: () => feed.close(),
  };
}

function streamed(events: ChatEvent[]) {
  const s = openStream(events);
  s.close();
  return s.response();
}

const answer = (text: string, prompt_tokens = 1000): ChatEvent[] => [
  { type: "message.start", message_id: 300 },
  { type: "delta", content: text },
  {
    type: "message.end",
    message_id: 300,
    finish_reason: "stop",
    usage: { prompt_tokens, completion_tokens: 5, total_tokens: prompt_tokens + 5 },
  },
];

const toolCall = (id: number, tool: string, args: Record<string, unknown>): ChatEvent[] => [
  { type: "message.start", message_id: 301 },
  { type: "message.end", message_id: 301, finish_reason: "tool_calls", usage: null },
  { type: "tool_call", tool_call_id: id, server: "filesystem", tool, arguments: args },
];

async function send(text: string) {
  const input = await screen.findByRole("textbox", { name: "Сообщение" });
  await userEvent.type(input, text);
  await userEvent.keyboard("{Meta>}{Enter}{/Meta}");
}

const feed = () => screen.findByRole("log", { name: "Диалог" });

beforeEach(() => {
  server.use(...createChatCore().handlers);
});

afterEach(() => localStorage.clear());

describe("new chat", () => {
  it("shows the logo, what is connected and the hints", async () => {
    renderApp("/chat/new");

    expect(await screen.findByRole("img", { name: "LLM Hub" })).toBeVisible();
    expect(
      await screen.findByText("2 провайдера, 3 локальные модели, 2 MCP-сервера"),
    ).toBeVisible();
    // The first skill by name, in the core's byte order: Latin before Cyrillic.
    for (const hint of ["/code-review", "@файл", "⌘K модель"]) {
      expect(screen.getByRole("button", { name: new RegExp(hint) })).toBeVisible();
    }
    expect(screen.getByRole("heading", { level: 1, name: "Новый чат" })).toBeVisible();
  });

  // After serve starts every server is "stopped" until used (api.md section 4): it still counts,
  // only the disabled and the failed ones do not.
  it("counts MCP servers that are on and have not failed", async () => {
    const after = (s: McpServer): McpServer =>
      s.status === "error" ? s : { ...s, status: "stopped", last_error: null };
    server.use(http.get("/api/mcp/servers", () => list(mcpServers.map(after))));

    renderApp("/chat/new");

    expect(
      await screen.findByText("2 провайдера, 3 локальные модели, 2 MCP-сервера"),
    ).toBeVisible();
  });

  it("sends message and renders streamed answer", async () => {
    const created: unknown[] = [];
    const sent: unknown[] = [];
    server.use(
      http.post("/api/conversations", async ({ request }) => {
        created.push(await request.clone().json());
        return undefined;
      }),
      http.post(MESSAGES, async ({ request }) => {
        sent.push(await request.clone().json());
        return undefined;
      }),
    );
    const { router } = renderApp("/chat/new");
    await screen.findByRole("button", { name: /claude-sonnet/ });

    await send("привет");

    expect(await within(await feed()).findByText("Это ответ мок-сервера.")).toBeVisible();
    expect(within(await feed()).getByText("привет")).toBeVisible();
    expect(created).toEqual([
      { model: "anthropic/claude-sonnet-4-5", skill_id: null, source: "gui" },
    ]);
    expect(sent).toEqual([{ content: "привет" }]);
    expect(router.state.location.pathname).toBe("/chat/100");
    expect(screen.queryByRole("img", { name: "LLM Hub" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Сообщение" })).toBeEnabled();
  });

  it.each([
    { text: "привет", title: "привет" },
    {
      text: "объясни разницу между REST и gRPC, у нас в docs/api.md описан текущий API и ещё много всего",
      title: "объясни разницу между REST и gRPC, у нас в docs/api.md…",
    },
  ])("names the new chat after its first message: $title", async ({ text, title }) => {
    const patches: unknown[] = [];
    server.use(
      http.patch("/api/conversations/:id", async ({ params, request }) => {
        patches.push({ id: params.id, body: await request.clone().json() });
        return undefined;
      }),
    );
    renderApp("/chat/new");

    await send(text);

    await within(await feed()).findByText("Это ответ мок-сервера.");
    await waitFor(() => expect(patches).toEqual([{ id: "100", body: { title } }]));
    expect(await screen.findByRole("heading", { level: 1, name: title })).toBeVisible();
    const recent = screen.getByRole("list", { name: "Недавние" });
    expect(await within(recent).findByRole("link", { name: title })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("a created chat shows its messages when opened again", async () => {
    renderApp("/chat/new");
    await send("привет");
    await within(await feed()).findByText("Это ответ мок-сервера.");
    const recent = screen.getByRole("list", { name: "Недавние" });

    await userEvent.click(within(recent).getByRole("link", { name: "Перевод README" }));
    await screen.findByRole("heading", { level: 1, name: "Перевод README" });
    await userEvent.click(await within(recent).findByRole("link", { name: "привет" }));

    const log = await feed();
    expect(await within(log).findByText("Это ответ мок-сервера.")).toBeVisible();
    expect(within(log).getByText("привет")).toBeVisible();
  });

  it("clicking the chat in Недавние during its first turn keeps the turn", async () => {
    const stream = openStream([{ type: "message.start", message_id: 300 }]);
    server.use(http.post(MESSAGES, () => stream.response()));
    renderApp("/chat/new");
    await send("привет");
    const recent = screen.getByRole("list", { name: "Недавние" });

    await userEvent.click(await within(recent).findByRole("link", { name: "привет" }));
    stream.push({ type: "delta", content: "Ответ дошёл." });

    expect(await within(await feed()).findByText("Ответ дошёл.")).toBeVisible();
    expect(stream.state.cancelled).toBe(false);
  });

  it("the model picker sets the model of the chat to create", async () => {
    const created: unknown[] = [];
    server.use(
      http.post("/api/conversations", async ({ request }) => {
        created.push(await request.clone().json());
        return undefined;
      }),
    );
    renderApp("/chat/new");

    await userEvent.click(await screen.findByRole("button", { name: /claude-sonnet/ }));
    await userEvent.click(await screen.findByRole("option", { name: /qwen2.5-coder:7b/ }));
    await send("привет");

    await waitFor(() =>
      expect(created).toEqual([
        { model: "ollama/qwen2.5-coder:7b", skill_id: null, source: "gui" },
      ]),
    );
  });
});

describe("conversation", () => {
  it("reload shows history with mcp_calls", async () => {
    renderApp("/chat/1");

    const log = await feed();
    expect(
      await within(log).findByText(
        "объясни разницу между REST и gRPC, у нас в docs/api.md описан текущий API",
      ),
    ).toBeVisible();
    const row = within(log).getByRole("button", { name: /filesystem\.read_file/ });
    expect(row).toHaveTextContent(`✓filesystem.read_file docs/api.md 1,2 КБ`);
    // The code block may be split into highlighted spans by now.
    expect(log).toHaveTextContent("service Orders {");
    expect(screen.getByRole("heading", { level: 1, name: "REST и gRPC" })).toBeVisible();
    expect(screen.getByText("anthropic")).toBeVisible();
    expect(screen.getByText("/научный-стиль")).toBeVisible();
  });

  it.each([
    { status: "ok" as const, mark: "✓", note: "" },
    { status: "error" as const, mark: "✗", note: ` ошибка` },
    { status: "denied" as const, mark: "✗", note: ` отказано` },
    { status: "timeout" as const, mark: "✗", note: ` нет решения` },
  ])(
    "renders tool call row from tool_call/tool_result: $status",
    async ({ status, mark, note }) => {
      server.use(
        http.post(MESSAGES, () =>
          streamed([
            ...toolCall(56, "read_file", { path: "README.md" }),
            {
              type: "tool_result",
              tool_call_id: 56,
              status,
              content: [{ type: "text", text: "x".repeat(300) }],
            },
            ...answer("Прочитал."),
            { type: "done" },
          ]),
        ),
      );
      renderApp("/chat/1");

      await send("прочитай README");

      const log = await feed();
      await within(log).findByText("Прочитал.");
      const row = within(log).getByRole("button", { name: /filesystem\.read_file README\.md/ });
      expect(row).toHaveTextContent(`${mark}filesystem.read_file README.md 300 Б${note}`);
      expect(row).toHaveAttribute("aria-expanded", "false");

      await userEvent.click(row);

      expect(row).toHaveAttribute("aria-expanded", "true");
      expect(within(log).getByText("x".repeat(300))).toBeVisible();
    },
  );

  it.each([
    { button: "Разрешить один раз", decision: "once" },
    // The core itself sets the tool's permission to allow on "always".
    { button: "Разрешать всегда", decision: "always" },
    { button: "Запретить", decision: "deny" },
  ])("approval card: $button", async ({ button, decision }) => {
    const stream = openStream([
      ...toolCall(57, "read_file", { path: "docs/api.md" }),
      { type: "tool_result", tool_call_id: 57, status: "ok", content: [] },
      ...toolCall(58, "write_file", { path: "docs/api.md", content: "## /orders/watch\nПодписка" }),
      {
        type: "approval_required",
        tool_call_id: 58,
        server: "filesystem",
        tool: "write_file",
        arguments: { path: "docs/api.md", content: "## /orders/watch\nПодписка" },
      },
    ]);
    const decisions: unknown[] = [];
    server.use(
      http.post(MESSAGES, () => stream.response()),
      http.post("/api/tool-calls/:id/decision", async ({ params, request }) => {
        decisions.push({ id: params.id, body: await request.json() });
        stream.push(
          {
            type: "tool_result",
            tool_call_id: 58,
            status: decision === "deny" ? "denied" : "ok",
            content: [],
          },
          ...answer("Готово."),
          { type: "done" },
        );
        stream.close();
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/chat/1");

    await send("добавь раздел");

    const card = await screen.findByRole("region", { name: "Разрешить вызов инструмента?" });
    expect(card).toHaveTextContent("шаг 2");
    expect(card).toHaveTextContent("filesystem.write_file path: docs/api.md");
    expect(within(card).getByText("+ ## /orders/watch")).toBeVisible();
    expect(screen.getByRole("textbox", { name: "Сообщение" })).toBeDisabled();
    expect(screen.getByRole("textbox", { name: "Сообщение" })).toHaveAttribute(
      "placeholder",
      "Ожидание подтверждения…",
    );

    await userEvent.click(within(card).getByRole("button", { name: button }));

    expect(await screen.findByText("Готово.")).toBeVisible();
    expect(
      screen.queryByRole("region", { name: "Разрешить вызов инструмента?" }),
    ).not.toBeInTheDocument();
    expect(decisions).toEqual([{ id: "58", body: { decision } }]);
    expect(screen.getByRole("textbox", { name: "Сообщение" })).toBeEnabled();
  });

  it("stop aborts the stream and re-enables input", async () => {
    const stream = openStream([
      { type: "message.start", message_id: 300 },
      { type: "delta", content: "Начало ответа" },
    ]);
    server.use(http.post(MESSAGES, () => stream.response()));
    renderApp("/chat/1");

    await send("расскажи длинно");
    await within(await feed()).findByText("Начало ответа");
    await userEvent.click(screen.getByRole("button", { name: "Остановить" }));

    await waitFor(() => expect(screen.getByRole("textbox", { name: "Сообщение" })).toBeEnabled());
    expect(screen.getByRole("button", { name: "Отправить" })).toBeVisible();
    expect(screen.getByText("Начало ответа")).toBeVisible();
    await waitFor(() => expect(stream.state.cancelled).toBe(true));
  });

  it.each([
    {
      name: "an error event",
      tail: [
        {
          type: "error",
          error: { message: "upstream 500", type: "api_error", code: "provider_error" },
        },
        { type: "done" },
      ] satisfies ChatEvent[],
      text: errorsRu.provider_error,
    },
    {
      name: "a cut without done",
      tail: [] satisfies ChatEvent[],
      text: errorsRu.stream_interrupted,
    },
  ])(
    "stream error shows dictionary text and keeps partial answer: $name",
    async ({ tail, text }) => {
      server.use(
        http.post(MESSAGES, () =>
          streamed([
            { type: "message.start", message_id: 300 },
            { type: "delta", content: "Частичный ответ" },
            ...tail,
          ]),
        ),
      );
      renderApp("/chat/1");

      await send("вопрос");

      expect(await screen.findByRole("alert")).toHaveTextContent(text);
      expect(screen.getByText("Частичный ответ")).toBeVisible();
      expect(screen.getByRole("textbox", { name: "Сообщение" })).toBeEnabled();
    },
  );

  it("conversation_busy shows message", async () => {
    server.use(
      http.post(MESSAGES, () => apiError(409, "conversation_busy", "a turn is already running")),
    );
    renderApp("/chat/1");

    await send("ещё вопрос");

    expect(await screen.findByRole("alert")).toHaveTextContent(errorsRu.conversation_busy);
    expect(screen.getByRole("textbox", { name: "Сообщение" })).toHaveValue("ещё вопрос");
  });

  it("context percent from usage", async () => {
    server.use(http.post(MESSAGES, () => streamed([...answer("Ок.", 24_000), { type: "done" }])));
    renderApp("/chat/1");

    await send("вопрос");

    // claude-sonnet has a 200k context; one status line, its labels told apart by colour.
    expect(await screen.findByText("контекст 12%")).toBeVisible();
    expect(screen.getByText(fullText("anthropic контекст 12% /научный-стиль"))).toBeVisible();
  });

  it.each([
    {
      file: new File(["line1\nline2"], "notes.txt", { type: "text/plain" }),
      part: { type: "text", text: '<file name="notes.txt">\nline1\nline2\n</file>' },
    },
    {
      file: new File([new Uint8Array([137, 80, 78, 71])], "pic.png", { type: "image/png" }),
      part: { type: "image_url", image_url: { url: "data:image/png;base64,iVBORw==" } },
    },
  ])("@ attaches $file.name as content part", async ({ file, part }) => {
    const sent: unknown[] = [];
    server.use(
      http.post(MESSAGES, async ({ request }) => {
        sent.push(await request.json());
        return streamed([...answer("Посмотрел."), { type: "done" }]);
      }),
    );
    renderApp("/chat/1");
    const input = await screen.findByRole("textbox", { name: "Сообщение" });

    await userEvent.type(input, "посмотри @");
    await userEvent.upload(screen.getByLabelText("Прикрепить файл"), file);
    expect(await screen.findByText(`@${file.name}`)).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Отправить" }));

    await screen.findByText("Посмотрел.");
    expect(sent).toEqual([{ content: [{ type: "text", text: "посмотри" }, part] }]);
  });

  it.each([
    {
      name: "a file over 20 MB",
      file: new File([new Uint8Array(21 * 1024 * 1024)], "dump.txt", { type: "text/plain" }),
      text: "Файлы больше 20 МБ: столько не отправить одним сообщением.",
    },
    {
      name: "a binary file",
      file: new File([new Uint8Array([1, 2, 0, 3])], "data.txt", { type: "text/plain" }),
      text: "Файл «data.txt» нельзя прикрепить: подходят текстовые файлы и картинки PNG, JPEG, GIF, WebP.",
    },
    {
      name: "an svg",
      file: new File(["<svg/>"], "pic.svg", { type: "image/svg+xml" }),
      text: "Файл «pic.svg» нельзя прикрепить: подходят текстовые файлы и картинки PNG, JPEG, GIF, WebP.",
    },
  ])("@ refuses $name", async ({ file, text }) => {
    renderApp("/chat/1");
    await screen.findByRole("textbox", { name: "Сообщение" });

    await userEvent.upload(screen.getByLabelText("Прикрепить файл"), file);

    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(screen.queryByText(`@${file.name}`)).not.toBeInTheDocument();
  });

  it("/ picks a skill for the chat", async () => {
    const patches: unknown[] = [];
    server.use(
      http.patch("/api/conversations/:id", async ({ request }) => {
        patches.push(await request.clone().json());
        return undefined;
      }),
    );
    renderApp("/chat/1");
    const input = await screen.findByRole("textbox", { name: "Сообщение" });

    await userEvent.type(input, "/code");
    await userEvent.click(await screen.findByRole("option", { name: /\/code-review/ }));

    expect(patches).toEqual([{ skill_id: 2 }]);
    expect(await screen.findByText("/code-review")).toBeVisible();
    expect(input).toHaveValue("");
  });

  it("a link in the answer opens in the system browser", async () => {
    const opened: unknown[] = [];
    server.use(
      http.post(MESSAGES, () =>
        streamed([...answer("См. [документацию](https://grpc.io/docs/)."), { type: "done" }]),
      ),
      http.post("/app/open-url", async ({ request }) => {
        opened.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/chat/1");

    await send("где почитать");
    await userEvent.click(await screen.findByRole("link", { name: "документацию" }));

    await waitFor(() => expect(opened).toEqual([{ url: "https://grpc.io/docs/" }]));
  });

  it("/ removes the skill of the chat", async () => {
    const patches: unknown[] = [];
    server.use(
      http.patch("/api/conversations/:id", async ({ request }) => {
        patches.push(await request.clone().json());
        return undefined;
      }),
    );
    renderApp("/chat/1");
    const input = await screen.findByRole("textbox", { name: "Сообщение" });
    await screen.findByText("/научный-стиль");

    await userEvent.type(input, "/");
    await userEvent.click(await screen.findByRole("option", { name: "без навыка" }));

    expect(patches).toEqual([{ skill_id: null }]);
    await waitFor(() => expect(screen.queryByText("/научный-стиль")).not.toBeInTheDocument());
  });

  it("the model picker works from the keyboard", async () => {
    const patches: unknown[] = [];
    server.use(
      http.patch("/api/conversations/:id", async ({ request }) => {
        patches.push(await request.clone().json());
        return undefined;
      }),
    );
    renderApp("/chat/1");
    await screen.findByRole("heading", { level: 1, name: "REST и gRPC" });

    await userEvent.keyboard("{Meta>}k{/Meta}");
    expect(await screen.findByRole("option", { name: /claude-sonnet/ })).toHaveFocus();
    await userEvent.keyboard("{ArrowDown}{Enter}");

    expect(patches).toEqual([{ model: "openai/gpt-4o-mini" }]);
    expect(screen.queryByRole("listbox", { name: "Модели" })).not.toBeInTheDocument();
  });

  it("Escape closes the model list without stopping the turn", async () => {
    const stream = openStream([{ type: "message.start", message_id: 300 }]);
    server.use(http.post(MESSAGES, () => stream.response()));
    renderApp("/chat/1");
    await send("вопрос");
    await userEvent.click(screen.getByRole("button", { name: /claude-sonnet/ }));

    await userEvent.keyboard("{Escape}");

    expect(screen.queryByRole("listbox", { name: "Модели" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Остановить" })).toBeVisible();
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByRole("button", { name: "Отправить" })).toBeVisible();
  });

  it("raw HTML of an answer never reaches the DOM", async () => {
    server.use(
      http.post(MESSAGES, () =>
        streamed([
          ...answer('Текст <img src="x" onerror="alert(1)"> и <script>alert(2)</script> конец.'),
          { type: "done" },
        ]),
      ),
    );
    renderApp("/chat/1");

    await send("вопрос");

    const log = await feed();
    await within(log).findByText(/конец/);
    expect(log.querySelector("img, script, [onerror]")).toBeNull();
  });

  it.each([
    {
      name: "a javascript: link",
      text: "Жми [сюда](javascript:alert(1)).",
      label: "сюда",
      opened: [],
    },
    {
      name: "a picture",
      text: "Схема: ![схема](https://example.com/a.png)",
      label: "схема",
      opened: [{ url: "https://example.com/a.png" }],
    },
  ])("$name opens only through the system browser", async ({ text, label, opened }) => {
    const calls: unknown[] = [];
    server.use(
      http.post(MESSAGES, () => streamed([...answer(text), { type: "done" }])),
      http.post("/app/open-url", async ({ request }) => {
        calls.push(await request.json());
        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderApp("/chat/1");

    await send("вопрос");
    const log = await feed();
    await userEvent.click(await within(log).findByText(label));

    await waitFor(() => expect(calls).toEqual(opened));
    expect(log.querySelector("img")).toBeNull();
  });

  it("tool_limit_reached shows the dictionary text", async () => {
    server.use(
      http.post(MESSAGES, () =>
        streamed([
          {
            type: "error",
            error: {
              message: "20 calls",
              type: "invalid_request_error",
              code: "tool_limit_reached",
            },
          },
          { type: "done" },
        ]),
      ),
    );
    renderApp("/chat/1");

    await send("вопрос");

    expect(await screen.findByRole("alert")).toHaveTextContent(errorsRu.tool_limit_reached);
  });

  it("leaving the chat while a call waits for approval closes the stream", async () => {
    const stream = openStream([
      ...toolCall(58, "write_file", { path: "a.md", content: "x" }),
      {
        type: "approval_required",
        tool_call_id: 58,
        server: "filesystem",
        tool: "write_file",
        arguments: { path: "a.md", content: "x" },
      },
    ]);
    server.use(http.post(MESSAGES, () => stream.response()));
    renderApp("/chat/1");
    await send("вопрос");
    await screen.findByRole("region", { name: "Разрешить вызов инструмента?" });

    await userEvent.click(screen.getByRole("link", { name: "Перевод README" }));

    await waitFor(() => expect(stream.state.cancelled).toBe(true));
  });

  it("context percent of a reopened chat comes from the last answer seen", async () => {
    localStorage.setItem("llmhub.context.1", "24000");

    renderApp("/chat/1");

    expect(await screen.findByText("контекст 12%")).toBeVisible();
  });

  it("a chat that is gone forgets its context and says so", async () => {
    localStorage.setItem("llmhub.context.999", "24000");

    renderApp("/chat/999");

    expect(await screen.findByRole("alert")).toHaveTextContent(errorsRu.conversation_not_found);
    expect(localStorage.getItem("llmhub.context.999")).toBeNull();
  });

  it("a long file write shows the first 200 lines of the diff", async () => {
    const content = Array.from({ length: 250 }, (_, i) => `line ${i + 1}`).join("\n");
    const args = { path: "big.md", content };
    server.use(
      http.post(MESSAGES, () =>
        openStream([
          ...toolCall(59, "write_file", args),
          {
            type: "approval_required",
            tool_call_id: 59,
            server: "filesystem",
            tool: "write_file",
            arguments: args,
          },
        ]).response(),
      ),
    );
    renderApp("/chat/1");

    await send("запиши");

    const card = await screen.findByRole("region", { name: "Разрешить вызов инструмента?" });
    expect(within(card).getByText("+ line 200")).toBeVisible();
    expect(within(card).queryByText("+ line 201")).not.toBeInTheDocument();
    expect(within(card).getByText("… ещё 50 строк")).toBeVisible();
  });
});
