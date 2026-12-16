import type { LogEntry } from "../../api/types";
import type { Period } from "./api";

export type Bucket = {
  /** Under the bar: «пн», «14», «7». */
  label: string;
  /** The whole name for screen readers: «пн, 7 декабря». */
  title: string;
  count: number;
};

const weekday = new Intl.DateTimeFormat("ru", { weekday: "short" });
const dayMonth = new Intl.DateTimeFormat("ru", { day: "numeric", month: "long" });

/**
 * Requests of the period by local hour (a day) or local day (a week, a month), oldest first,
 * the current one last.
 */
export function buckets(entries: LogEntry[], period: Period, now: Date): Bucket[] {
  const hourly = period === "24h";
  const size = { "24h": 24, "7d": 7, "30d": 30 }[period];
  const starts: number[] = [];
  for (let i = size - 1; i >= 0; i--) {
    const y = now.getFullYear();
    const m = now.getMonth();
    const d = now.getDate();
    starts.push((hourly ? new Date(y, m, d, now.getHours() - i) : new Date(y, m, d - i)).getTime());
  }
  const counts = starts.map(() => 0);
  for (const e of entries) {
    const t = new Date(e.created_at).getTime();
    // The core's period starts before the first bar (24 hours back, the bars from a whole
    // hour or day): such entries count in the first bar, so the bars add up to the total.
    const i = Math.max(
      0,
      starts.findLastIndex((start) => t >= start),
    );
    counts[i] = (counts[i] ?? 0) + 1;
  }
  return starts.map((start, i) => {
    const at = new Date(start);
    const day = `${weekday.format(at)}, ${dayMonth.format(at)}`;
    return {
      label: hourly
        ? String(at.getHours())
        : period === "7d"
          ? weekday.format(at)
          : String(at.getDate()),
      title: hourly ? `${day}, ${at.getHours()}:00` : day,
      count: counts[i] ?? 0,
    };
  });
}
