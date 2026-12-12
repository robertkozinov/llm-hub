// What figures 15 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { LogEntry, LogSummaryRow } from "../../api/types";

function logEntry(
  id: number,
  time: string,
  provider: string,
  model: string,
  client: string,
  tokens: [number, number] | null,
  latency_ms: number,
  status = 200,
): LogEntry {
  return {
    id,
    created_at: `2026-12-12T${time}:00Z`,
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

/** Figure 15, newest first. */
export const log: LogEntry[] = [
  logEntry(981, "14:32", "anthropic", "claude-sonnet-4-5", "gui", [3000, 412], 1800),
  logEntry(980, "14:28", "ollama", "qwen2.5-coder:7b", "cli", [1700, 280], 2400),
  logEntry(979, "14:15", "openai", "gpt-4o-mini", "api", null, 300, 429),
];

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
