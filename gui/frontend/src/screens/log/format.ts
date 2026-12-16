// Numbers as figure 15 shows them: Russian grouping, units after a no-break space.
const NBSP = " ";

export const DASH = "—";

const ru = (n: number, digits = 0) =>
  n.toLocaleString("ru-RU", { minimumFractionDigits: digits, maximumFractionDigits: digits });

export const count = (n: number) => ru(n);

/** «3 412», «45 тыс.», «1,2 млн». */
export function tokens(n: number): string {
  if (n < 10_000) return ru(n);
  if (n < 1_000_000) return `${ru(Math.round(n / 1000))}${NBSP}тыс.`;
  return `${ru(n / 1_000_000, 1)}${NBSP}млн`;
}

export const percent = (share: number) => `${Math.round(share * 100)}${NBSP}%`;

/** «1,8 с». */
export const seconds = (ms: number) => `${ru(ms / 1000, 1)}${NBSP}с`;

/** «$0,014», «$3,18». */
export function usd(n: number): string {
  if (n === 0) return "$0";
  return `$${n < 1 ? n.toLocaleString("ru-RU", { maximumSignificantDigits: 2 }) : ru(n, 2)}`;
}

const clock = new Intl.DateTimeFormat("ru", { hour: "2-digit", minute: "2-digit" });
const dated = new Intl.DateTimeFormat("ru", {
  day: "2-digit",
  month: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
});

/** «14:32» today, «11.12, 14:32» before. */
export function time(iso: string, now: Date): string {
  const at = new Date(iso);
  return at.toDateString() === now.toDateString() ? clock.format(at) : dated.format(at);
}
