// What figure 15 of the interim report shows, as the core would return it: a week up to
// Sunday 13 December 2026, 15:00 Moscow time (the e2e snapshot fixes the clock and zone there).
// Screens are compared with the figures on this data: change it together with them.
import type { LogEntry, LogSummaryRow } from "../../api/types";

type Model = { provider: string; model: string; client: string; share: number };

const MODELS: Model[] = [
  { provider: "anthropic", model: "claude-sonnet-4-5", client: "gui", share: 120 },
  { provider: "ollama", model: "qwen2.5-coder:7b", client: "cli", share: 92 },
  { provider: "openai", model: "gpt-4o-mini", client: "api", share: 36 },
];

function logEntry(
  id: number,
  at: string,
  { provider, model, client }: Model,
  tokens: [number, number] | null,
  latency_ms: number,
  status = 200,
): LogEntry {
  return {
    id,
    created_at: at,
    provider,
    model,
    client,
    stream: true,
    status,
    error_code: status === 200 ? null : "rate_limit_exceeded",
    prompt_tokens: tokens?.[0] ?? null,
    completion_tokens: tokens?.[1] ?? null,
    cost_usd: provider === "ollama" || !tokens ? null : (tokens[0] * 3 + tokens[1] * 15) / 1e6,
    first_token_ms: tokens ? 420 : null,
    latency_ms,
  };
}

const [claude, qwen, gpt] = MODELS as [Model, Model, Model];

/** The three rows the figure shows, newest first. */
const shown: LogEntry[] = [
  logEntry(1248, "2026-12-13T11:32:00Z", claude, [3000, 412], 1800),
  logEntry(1247, "2026-12-13T11:28:00Z", qwen, [1700, 280], 2400),
  logEntry(1246, "2026-12-13T11:15:00Z", gpt, null, 300, 429),
];

/**
 * The rest of the week, so that the bars come out as on the figure: requests per day from
 * Monday 7 December to Sunday, 248 in all with the three above, models in the summary's shares.
 */
function week(): LogEntry[] {
  const perDay = [38, 21, 52, 30, 65, 27, 12];
  const total = perDay.reduce((a, b) => a + b, 0);
  const all = MODELS.reduce((a, m) => a + m.share, 0);
  const given = MODELS.map(() => 0);
  const entries: LogEntry[] = [];
  let k = 0;
  perDay.forEach((count, day) => {
    // Monday starts after 15:00 Moscow (a week back from the clock), Sunday ends before 14:15.
    const from = day === 0 ? 12.5 : 6;
    const to = day === 6 ? 11 : 19;
    for (let i = 0; i < count; i++, k++) {
      // The model furthest behind its share goes next: the mix stays even through the week.
      const next = MODELS.map((m, j) => (m.share * (k + 1)) / all - (given[j] ?? 0));
      const j = next.indexOf(Math.max(...next));
      given[j] = (given[j] ?? 0) + 1;
      const hours = from + ((to - from) * i) / count;
      const at = new Date(Date.UTC(2026, 11, 7 + day, 0, Math.round(hours * 60)));
      const failed = k === 40 || k === 150;
      entries.push(
        logEntry(
          1000 + k,
          at.toISOString(),
          MODELS[j] as Model,
          failed ? null : [800 + ((k * 137) % 3000), 100 + ((k * 53) % 600)],
          failed ? 400 : 600 + ((k * 211) % 3000),
          failed ? 429 : 200,
        ),
      );
    }
  });
  if (entries.length !== total) throw new Error("the week is miscounted");
  return entries.reverse();
}

/** Newest first, as the core lists it. */
export const log: LogEntry[] = [...shown, ...week()];

export const logSummary: LogSummaryRow[] = [
  {
    key: "anthropic/claude-sonnet-4-5",
    requests: 120,
    errors: 1,
    prompt_tokens: 610_000,
    completion_tokens: 90_000,
    cost_usd: 3.18,
    unpriced_requests: 0,
    avg_latency_ms: 2100,
  },
  {
    key: "ollama/qwen2.5-coder:7b",
    requests: 92,
    errors: 0,
    prompt_tokens: 330_000,
    completion_tokens: 60_000,
    cost_usd: 0,
    unpriced_requests: 92,
    avg_latency_ms: 2600,
  },
  {
    key: "openai/gpt-4o-mini",
    requests: 36,
    errors: 2,
    prompt_tokens: 90_000,
    completion_tokens: 20_000,
    cost_usd: 0.026,
    unpriced_requests: 0,
    avg_latency_ms: 700,
  },
];
