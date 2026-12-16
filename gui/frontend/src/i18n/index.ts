// Error texts by code (ADR 10): the core's message is English and for programs; the user sees
// the dictionary text in the chosen language, or the message when the code is not in it.
import { errorsEn } from "./errors.en";
import { errorsRu } from "./errors.ru";

export type Lang = "ru" | "en";

const dictionaries = { ru: errorsRu, en: errorsEn } as const;

export function errorText(e: unknown, lang: Lang = "ru"): string {
  const dict: Record<string, string> = dictionaries[lang];
  if (typeof e === "object" && e !== null) {
    const { code, message } = e as { code?: unknown; message?: unknown };
    if (typeof code === "string" && Object.hasOwn(dict, code) && code !== "unknown") {
      return dict[code] as string;
    }
    if (typeof message === "string" && message) return message;
  }
  return dict.unknown as string;
}
