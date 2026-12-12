import { api, apiList } from "../../api/client";
import type { LogEntry, LogSummary, Provider } from "../../api/types";

export type Period = "24h" | "7d" | "30d";

const PAGE = 1000;
/** A busy month would take hundreds of requests; past this the chart shows the newest ones. */
export const MAX_PAGES = 20;

export type PeriodLog = { entries: LogEntry[]; partial: boolean };

/** The entries of the period: the core gives at most 1000 a page, older ones by `before`. */
export async function periodLog(since: Period): Promise<PeriodLog> {
  const all: LogEntry[] = [];
  let before: number | undefined;
  for (let pages = 1; ; pages++) {
    const query = `since=${since}&limit=${PAGE}${before === undefined ? "" : `&before=${before}`}`;
    const page = await apiList<LogEntry>(`/api/log?${query}`);
    all.push(...page);
    if (page.length < PAGE) return { entries: all, partial: false };
    if (pages === MAX_PAGES) return { entries: all, partial: true };
    before = Math.min(...page.map((e) => e.id));
  }
}

export const logSummary = (since: Period) => api<LogSummary>(`/api/log/summary?since=${since}`);

export const listProviders = () => apiList<Provider>("/api/providers");
