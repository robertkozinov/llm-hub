import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LogEntry } from "../../api/types";
import { apiError, list } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { renderApp } from "../../test/render";

// Sunday afternoon in the machine's zone: days of the chart are local days.
const NOW = new Date(2026, 11, 13, 15, 0);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
});
afterEach(() => {
  vi.useRealTimers();
});

function entry(id: number, at: Date, fields: Partial<LogEntry> = {}): LogEntry {
  return {
    id,
    created_at: at.toISOString(),
    provider: "openai",
    model: "gpt-4o-mini",
    client: "api",
    stream: true,
    status: 200,
    error_code: null,
    prompt_tokens: 100,
    completion_tokens: 20,
    cost_usd: 0.001,
    first_token_ms: 200,
    latency_ms: 1000,
    ...fields,
  };
}

/** The core's log route over the given entries (newest first), recording each page asked. */
function serveLog(entries: LogEntry[]) {
  const asked: Record<string, string>[] = [];
  server.use(
    http.get("/api/log", ({ request }) => {
      const query = new URL(request.url).searchParams;
      asked.push(Object.fromEntries(query));
      const before = Number(query.get("before") ?? Infinity);
      const limit = Number(query.get("limit") ?? 100);
      return list(entries.filter((e) => e.id < before).slice(0, limit));
    }),
  );
  return asked;
}

/** Russian number formatting puts no-break spaces between groups and before units. */
function plain(text: string | null | undefined) {
  return text?.replace(/[\u00a0\u202f]/g, " ");
}

function table() {
  return screen.getByRole("table", { name: "Запросы" });
}

function column(name: string) {
  const headers = within(table()).getAllByRole("columnheader");
  const index = headers.findIndex((h) => h.textContent?.startsWith(name));
  return within(table())
    .getAllByRole("row")
    .slice(1)
    .map((row) => plain(within(row).getAllByRole("cell")[index]?.textContent));
}

const at = (day: number, hour: number) => new Date(2026, 11, day, hour, 0);

describe("Log", () => {
  it("log summary cards", async () => {
    renderApp("/log");

    const cards = [
      { name: "Запросов", value: "248" },
      { name: "Токенов", value: "1,2 млн" },
      { name: "Доля локальных", value: "37 %" },
      { name: "Ошибок", value: "3" },
    ];
    for (const { name, value } of cards) {
      const card = await screen.findByRole("group", { name });
      await waitFor(() => expect(plain(card.textContent)).toContain(value));
    }
  });

  it.each([
    { period: "День", since: "24h" },
    { period: "Неделя", since: "7d" },
    { period: "Месяц", since: "30d" },
  ])("$period asks the core for since=$since", async ({ period, since }) => {
    const asked = serveLog([]);
    const summaries: string[] = [];
    server.use(
      http.get("/api/log/summary", ({ request }) => {
        summaries.push(new URL(request.url).searchParams.get("since") ?? "");
      }),
    );
    renderApp("/log");

    await userEvent.click(await screen.findByRole("radio", { name: period }));

    expect(screen.getByRole("radio", { name: period })).toBeChecked();
    await waitFor(() => expect(summaries).toContain(since));
    await waitFor(() => expect(asked.map((q) => q.since)).toContain(since));
  });

  it("daily chart aggregates pages", async () => {
    // More than one page of 1000: the chart must follow `before` to the start of the week.
    const perDay = { 7: 100, 8: 150, 9: 200, 10: 250, 11: 300, 12: 120, 13: 80 };
    const entries: LogEntry[] = [];
    let id = 2000;
    for (const [day, count] of Object.entries(perDay).reverse()) {
      for (let i = 0; i < count; i++) entries.push(entry(id--, at(Number(day), 14)));
    }
    const asked = serveLog(entries);
    renderApp("/log");

    const chart = await screen.findByRole("list", { name: "Запросы по дням" });
    await waitFor(() =>
      expect(
        within(chart)
          .getAllByRole("listitem")
          .map((li) => li.getAttribute("aria-label")),
      ).toEqual([
        "пн, 7 декабря: 100",
        "вт, 8 декабря: 150",
        "ср, 9 декабря: 200",
        "чт, 10 декабря: 250",
        "пт, 11 декабря: 300",
        "сб, 12 декабря: 120",
        "вс, 13 декабря: 80",
      ]),
    );
    expect(asked).toEqual([
      { since: "7d", limit: "1000" },
      { since: "7d", limit: "1000", before: String(entries[999]?.id) },
    ]);
  });

  it("a full page of exactly 1000 asks once more and stops at the empty one", async () => {
    const entries = Array.from({ length: 1000 }, (_, i) => entry(5000 - i, at(12, 10)));
    const asked = serveLog(entries);
    renderApp("/log");

    await waitFor(() => expect(asked).toHaveLength(2));
    expect(asked[1]).toEqual({ since: "7d", limit: "1000", before: "4001" });
    expect(screen.queryByText(/Диаграмма — по последним/)).toBeNull();
  });

  it("stops paging at 20 pages and says the chart is partial", async () => {
    const asked: string[] = [];
    server.use(
      http.get("/api/log", ({ request }) => {
        const before = Number(new URL(request.url).searchParams.get("before") ?? 1e9);
        asked.push(String(before));
        return list(Array.from({ length: 1000 }, (_, i) => entry(before - 1 - i, at(12, 10))));
      }),
    );
    renderApp("/log");

    expect(
      await screen.findByText("Диаграмма — по последним 20 000 запросам периода.", {
        normalizer: (t) => t.replace(/[\u00a0\u202f]/g, " "),
      }),
    ).toBeVisible();
    expect(asked).toHaveLength(20);
  });

  it("puts requests older than the first bar into it", async () => {
    // A day: the bars start at 16:00 yesterday (the 24th is the current hour), the core gives
    // 24 hours back, from 15:00.
    serveLog([entry(2, at(13, 14)), entry(1, new Date(2026, 11, 12, 15, 30))]);
    renderApp("/log");

    await userEvent.click(await screen.findByRole("radio", { name: "День" }));

    const chart = screen.getByRole("list", { name: "Запросы по часам" });
    await waitFor(() =>
      expect(within(chart).getAllByRole("listitem")[0]).toHaveAttribute(
        "aria-label",
        "сб, 12 декабря, 16:00: 1",
      ),
    );
  });

  it("shows an error of the core", async () => {
    server.use(http.get("/api/log", () => apiError(500, "internal_error", "database is locked")));
    renderApp("/log");

    expect(await screen.findByRole("alert")).toHaveTextContent("Внутренняя ошибка");
  });

  describe("table", () => {
    const rows = [
      entry(3, at(13, 14), {
        model: "claude-sonnet-4-5",
        provider: "anthropic",
        client: "gui",
        latency_ms: 1800,
        prompt_tokens: 3000,
        completion_tokens: 412,
      }),
      entry(2, at(13, 13), {
        model: "qwen2.5-coder:7b",
        provider: "ollama",
        client: "cli",
        latency_ms: 2400,
        prompt_tokens: 1700,
        completion_tokens: 280,
        cost_usd: null,
      }),
      entry(1, at(13, 12), {
        model: "gpt-4o-mini",
        client: "api",
        latency_ms: 300,
        prompt_tokens: null,
        completion_tokens: null,
        cost_usd: null,
        status: 429,
        error_code: "rate_limit_exceeded",
      }),
    ];

    it.each([
      {
        // Unknown tokens stay last whichever way the column is sorted.
        header: "Токены",
        asc: ["qwen2.5-coder:7b", "claude-sonnet-4-5", "gpt-4o-mini"],
        desc: ["claude-sonnet-4-5", "qwen2.5-coder:7b", "gpt-4o-mini"],
      },
      {
        header: "Задержка",
        asc: ["gpt-4o-mini", "claude-sonnet-4-5", "qwen2.5-coder:7b"],
        desc: ["qwen2.5-coder:7b", "claude-sonnet-4-5", "gpt-4o-mini"],
      },
      {
        header: "Модель",
        asc: ["claude-sonnet-4-5", "gpt-4o-mini", "qwen2.5-coder:7b"],
        desc: ["qwen2.5-coder:7b", "gpt-4o-mini", "claude-sonnet-4-5"],
      },
      {
        header: "Время",
        asc: ["gpt-4o-mini", "qwen2.5-coder:7b", "claude-sonnet-4-5"],
        desc: ["claude-sonnet-4-5", "qwen2.5-coder:7b", "gpt-4o-mini"],
      },
    ])("table sorts by $header", async ({ header, asc, desc }) => {
      serveLog(rows);
      renderApp("/log");
      await waitFor(() => expect(column("Модель")).toHaveLength(3));
      const button = within(table()).getByRole("button", { name: header });

      // A new column starts ascending; time, sorted newest first already, turns around.
      await userEvent.click(button);
      expect(column("Модель")).toEqual(asc);
      expect(button.closest("th")).toHaveAttribute("aria-sort", "ascending");

      await userEvent.click(button);
      expect(column("Модель")).toEqual(desc);
      expect(button.closest("th")).toHaveAttribute("aria-sort", "descending");
    });

    it("starts newest first", async () => {
      serveLog(rows);
      renderApp("/log");

      await waitFor(() =>
        expect(column("Модель")).toEqual(["claude-sonnet-4-5", "qwen2.5-coder:7b", "gpt-4o-mini"]),
      );
    });

    it.each([
      { filter: "Модель", value: "qwen2.5-coder:7b", models: ["qwen2.5-coder:7b"] },
      { filter: "Клиент", value: "gui", models: ["claude-sonnet-4-5"] },
    ])("table filters by $filter", async ({ filter, value, models }) => {
      serveLog(rows);
      renderApp("/log");
      await waitFor(() => expect(column("Модель")).toHaveLength(3));

      await userEvent.click(screen.getByRole("button", { name: "Фильтр" }));
      await userEvent.selectOptions(screen.getByRole("combobox", { name: filter }), value);

      expect(column("Модель")).toEqual(models);
    });

    it.each([
      { header: "Стоимость", values: ["$0,014", "—", "—"] },
      { header: "Токены", values: ["3 412", "1 980", "—"] },
    ])("null $header shows dash", async ({ header, values }) => {
      const [claude, ...rest] = rows;
      serveLog([{ ...(claude as LogEntry), cost_usd: 0.01417 }, ...rest]);
      renderApp("/log");

      await waitFor(() => expect(column(header)).toEqual(values));
    });
  });
});
