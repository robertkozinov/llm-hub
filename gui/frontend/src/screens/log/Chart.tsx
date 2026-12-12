import type { Bucket } from "./aggregate";
import styles from "./Log.module.css";

/** Bars of figure 15: the busiest one in the accent colour, the rest dimmed. */
export function Chart({ buckets, hourly }: { buckets: Bucket[]; hourly: boolean }) {
  const max = Math.max(0, ...buckets.map((b) => b.count));
  return (
    <ul className={styles.chart} aria-label={hourly ? "Запросы по часам" : "Запросы по дням"}>
      {buckets.map((b) => (
        <li key={b.title} className={styles.column} aria-label={`${b.title}: ${b.count}`}>
          <span className={styles.track}>
            <span
              className={styles.bar}
              data-top={max > 0 && b.count === max ? "" : undefined}
              style={{ height: max > 0 ? `${(b.count / max) * 100}%` : 0 }}
            />
          </span>
          <span className={styles.label} aria-hidden>
            {b.label}
          </span>
        </li>
      ))}
    </ul>
  );
}
