import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useMemo, useState, type ReactNode } from "react";
import type { LogEntry, LogSummaryRow, Provider } from "../../api/types";
import { ScreenToolbar } from "../../app/Toolbar";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Segmented } from "../../ui/Segmented";
import { buckets } from "./aggregate";
import { listProviders, logSummary, periodLog, type Period } from "./api";
import { Chart } from "./Chart";
import { count, DASH, percent, tokens } from "./format";
import { LogTable, type Filter } from "./LogTable";
import styles from "./Log.module.css";

const PERIODS: { value: Period; label: string }[] = [
  { value: "24h", label: "День" },
  { value: "7d", label: "Неделя" },
  { value: "30d", label: "Месяц" },
];

const NO_FILTER: Filter = { model: "", client: "" };

function totals(rows: LogSummaryRow[], providers: Provider[] | undefined) {
  const sum = (f: (r: LogSummaryRow) => number) => rows.reduce((n, r) => n + f(r), 0);
  const requests = sum((r) => r.requests);
  const local = new Set(providers?.filter((p) => p.kind === "local").map((p) => p.code));
  // Summary keys are "<provider>/<model>".
  const localRequests = sum((r) => (local.has(r.key.split("/")[0] ?? "") ? r.requests : 0));
  const top = rows.reduce<LogSummaryRow | undefined>(
    (best, r) => (!best || r.requests > best.requests ? r : best),
    undefined,
  );
  return {
    requests,
    tokens: sum((r) => r.prompt_tokens + r.completion_tokens),
    localShare: providers && requests > 0 ? localRequests / requests : null,
    errors: sum((r) => r.errors),
    topModel: top?.key,
  };
}

const distinct = (entries: LogEntry[], f: (e: LogEntry) => string) =>
  [...new Set(entries.map(f))].sort((a, b) => a.localeCompare(b));

/** Figure 15: totals of the period, requests by day, the requests themselves. */
export default function LogScreen() {
  const [period, setPeriod] = useState<Period>("7d");
  const [filtering, setFiltering] = useState(false);
  const [filter, setFilter] = useState<Filter>(NO_FILTER);

  // Switching periods back and forth reuses what was loaded half a minute ago; while a period
  // loads, the previous one stays on screen instead of an empty one.
  const cached = { staleTime: 30_000, placeholderData: keepPreviousData };
  const summary = useQuery({
    queryKey: ["log", "summary", period],
    queryFn: () => logSummary(period),
    ...cached,
  });
  const providers = useQuery({ queryKey: ["log", "providers"], queryFn: listProviders });
  const log = useQuery({
    queryKey: ["log", "entries", period],
    queryFn: () => periodLog(period),
    ...cached,
  });

  const now = new Date();
  const entries = useMemo(() => log.data?.entries ?? [], [log.data]);
  const sums = summary.data ? totals(summary.data.data, providers.data) : undefined;
  const error = summary.error ?? log.error;

  return (
    <>
      <ScreenToolbar
        title="Журнал"
        actions={
          <>
            <Segmented label="Период" options={PERIODS} value={period} onChange={setPeriod} />
            <Button
              variant="icon"
              icon="filter"
              aria-label="Фильтр"
              aria-pressed={filtering}
              className={filter.model || filter.client ? styles.filterOn : undefined}
              onClick={() => {
                setFiltering(!filtering);
                setFilter(NO_FILTER);
              }}
            />
          </>
        }
      />
      <div className={styles.screen}>
        {error && (
          <p role="alert" className={styles.error}>
            {errorText(error)}
          </p>
        )}
        <div className={styles.cards}>
          <Card name="Запросов">{sums && count(sums.requests)}</Card>
          <Card name="Токенов">{sums && tokens(sums.tokens)}</Card>
          <Card name="Доля локальных" tone="accent">
            {sums && (sums.localShare === null ? DASH : percent(sums.localShare))}
          </Card>
          <Card name="Ошибок" tone="error">
            {sums && count(sums.errors)}
          </Card>
        </div>

        <div className={styles.chartBox}>
          <Chart buckets={buckets(entries, period, now)} hourly={period === "24h"} />
        </div>
        {log.data?.partial && (
          <p className={styles.note}>
            Диаграмма — по последним {count(entries.length)} запросам периода.
          </p>
        )}

        {filtering && (
          <div className={styles.filters}>
            <Select
              label="Модель"
              value={filter.model}
              options={distinct(entries, (e) => e.model)}
              onChange={(model) => setFilter({ ...filter, model })}
            />
            <Select
              label="Клиент"
              value={filter.client}
              options={distinct(entries, (e) => e.client)}
              onChange={(client) => setFilter({ ...filter, client })}
            />
          </div>
        )}
        {log.isSuccess && (
          <LogTable entries={entries} filter={filter} topModel={sums?.topModel} now={now} />
        )}
      </div>
    </>
  );
}

function Card({
  name,
  tone,
  children,
}: {
  name: string;
  tone?: "accent" | "error";
  children: ReactNode;
}) {
  return (
    <div role="group" aria-label={name} className={styles.card}>
      <span>{name}</span>
      <span className={[styles.value, tone && styles[tone]].filter(Boolean).join(" ")}>
        {children}
      </span>
    </div>
  );
}

function Select({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: string[];
  onChange: (value: string) => void;
}) {
  return (
    <label className={styles.select}>
      {label}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Все</option>
        {options.map((o) => (
          <option key={o}>{o}</option>
        ))}
      </select>
    </label>
  );
}
