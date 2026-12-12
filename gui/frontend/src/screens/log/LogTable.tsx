import { useMemo, useState } from "react";
import type { LogEntry } from "../../api/types";
import { Icon } from "../../ui/Icon";
import { DASH, seconds, time, tokens, usd } from "./format";
import styles from "./Log.module.css";

export type Filter = { model: string; client: string };

const ROWS = 200;

const total = (e: LogEntry) =>
  e.prompt_tokens === null && e.completion_tokens === null
    ? null
    : (e.prompt_tokens ?? 0) + (e.completion_tokens ?? 0);

type Column = {
  key: string;
  title: string;
  value: (e: LogEntry) => string | number | null;
};

const COLUMNS: Column[] = [
  { key: "time", title: "Время", value: (e) => e.id },
  { key: "model", title: "Модель", value: (e) => e.model },
  { key: "client", title: "Клиент", value: (e) => e.client },
  { key: "tokens", title: "Токены", value: total },
  { key: "cost", title: "Стоимость", value: (e) => e.cost_usd },
  { key: "latency", title: "Задержка", value: (e) => e.latency_ms },
  { key: "status", title: "Код", value: (e) => e.status },
];

function compare(a: string | number, b: string | number): number {
  return typeof a === "string" ? a.localeCompare(String(b)) : a - Number(b);
}

type Sort = { key: string; dir: "ascending" | "descending" };

type Props = {
  entries: LogEntry[];
  filter: Filter;
  /** "<provider>/<model>" with the most requests, drawn in the accent colour (figure 15). */
  topModel?: string;
  now: Date;
};

export function LogTable({ entries, filter, topModel, now }: Props) {
  const [sort, setSort] = useState<Sort>({ key: "time", dir: "descending" });

  const rows = useMemo(() => {
    const column = COLUMNS.find((c) => c.key === sort.key) as Column;
    const sign = sort.dir === "ascending" ? 1 : -1;
    return entries
      .filter(
        (e) =>
          (!filter.model || e.model === filter.model) &&
          (!filter.client || e.client === filter.client),
      )
      .sort((a, b) => {
        const x = column.value(a);
        const y = column.value(b);
        // Unknown values stay at the bottom in both directions.
        if (x === null || y === null) return x === y ? 0 : x === null ? 1 : -1;
        return sign * compare(x, y);
      });
  }, [entries, filter, sort]);

  function toggle(key: string) {
    setSort((s) =>
      s.key === key
        ? { key, dir: s.dir === "ascending" ? "descending" : "ascending" }
        : { key, dir: "ascending" },
    );
  }

  return (
    <div className={styles.tableBox}>
      <table className={styles.table} aria-label="Запросы">
        <thead>
          <tr>
            {COLUMNS.map((c) => (
              <th key={c.key} aria-sort={sort.key === c.key ? sort.dir : undefined}>
                <button type="button" className={styles.sort} onClick={() => toggle(c.key)}>
                  {c.title}
                  {sort.key === c.key && (
                    <Icon name="chevron-down" size={10} className={styles.sortMark} aria-hidden />
                  )}
                </button>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.slice(0, ROWS).map((e) => {
            const sum = total(e);
            return (
              <tr key={e.id}>
                <td className={styles.muted}>{time(e.created_at, now)}</td>
                <td
                  className={`${e.provider}/${e.model}` === topModel ? styles.accent : styles.link}
                >
                  {e.model}
                </td>
                <td>{e.client}</td>
                <td>{sum === null ? DASH : tokens(sum)}</td>
                <td>{e.cost_usd === null ? DASH : usd(e.cost_usd)}</td>
                <td>{seconds(e.latency_ms)}</td>
                <td className={e.status < 400 ? styles.ok : styles.failed}>{e.status}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {rows.length === 0 && <p className={styles.empty}>За этот период запросов нет.</p>}
      {rows.length > ROWS && (
        <p className={styles.empty}>
          Показаны первые {ROWS} из {rows.length}. Сузьте период или фильтр.
        </p>
      )}
    </div>
  );
}
