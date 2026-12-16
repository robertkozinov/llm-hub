import type { McpContent, ToolArguments } from "../../api/types";

const decimal = new Intl.NumberFormat("ru", { maximumFractionDigits: 1 });

/** «1,2 КБ», «300 Б»: the size of what a tool returned. */
export function formatBytes(n: number): string {
  if (n < 1024) return `${n} Б`;
  if (n < 1024 * 1024) return `${decimal.format(n / 1024)} КБ`;
  return `${decimal.format(n / 1024 / 1024)} МБ`;
}

/** Russian plural: one (1, 21), few (2–4, 22–24), many (0, 5–20, 25…). */
export function plural(n: number, [one, few, many]: [string, string, string]): string {
  const rules = new Intl.PluralRules("ru").select(n);
  const word = rules === "one" ? one : rules === "few" ? few : many;
  return `${n} ${word}`;
}

/** «4,1 тыс. токенов»: thousands from 1000, like the approval card of figure 8. */
export function formatTokens(n: number): string {
  if (n < 1000) return plural(n, ["токен", "токена", "токенов"]);
  return `${decimal.format(n / 1000)} тыс. токенов`;
}

/** UTF-8 size of the text parts of a tool result; other parts count as their JSON. */
export function resultBytes(content: McpContent[]): number {
  const encoder = new TextEncoder();
  return content.reduce(
    (sum, part) => sum + encoder.encode(part.text ?? JSON.stringify(part)).length,
    0,
  );
}

export function resultText(content: McpContent[]): string {
  return content.map((part) => part.text ?? JSON.stringify(part, null, 2)).join("\n");
}

const MAIN_ARGUMENTS = ["path", "url", "query", "name", "title"];

/** The one argument shown on a tool call row: the path for files, the URL for fetch, … */
export function mainArgument(args: ToolArguments): string {
  if (typeof args === "string") return args.length > 60 ? `${args.slice(0, 60)}…` : args;
  const key =
    MAIN_ARGUMENTS.find((k) => typeof args[k] === "string") ??
    Object.keys(args).find((k) => typeof args[k] === "string");
  const value = key === undefined ? "" : String(args[key]);
  return value.length > 60 ? `${value.slice(0, 60)}…` : value;
}

/** A new chat's title: its first message up to ~60 characters, cut at a word. */
export function titleFrom(text: string, max = 60): string {
  const flat = text.replace(/\s+/g, " ").trim();
  if (flat.length <= max) return flat;
  const cut = flat.slice(0, max);
  const space = cut.lastIndexOf(" ");
  return `${(space > max / 2 ? cut.slice(0, space) : cut).replace(/[\s,.;:]+$/, "")}…`;
}
