import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { ERROR_CODES } from "../api/types";
import { errorsEn } from "./errors.en";
import { errorsRu } from "./errors.ru";
import { errorText } from "./index";

describe("errorText", () => {
  it.each([
    {
      name: "known code, Russian by default",
      error: new ApiError("provider rejected", 400, "provider_key_rejected"),
      lang: undefined,
      want: errorsRu.provider_key_rejected,
    },
    {
      name: "known code in English",
      error: new ApiError("provider rejected", 400, "provider_key_rejected"),
      lang: "en" as const,
      want: errorsEn.provider_key_rejected,
    },
    {
      name: "unknown code falls back to the message",
      error: new ApiError("model is overloaded", 400, "overloaded_error"),
      lang: undefined,
      want: "model is overloaded",
    },
    {
      name: "no code falls back to the message",
      error: new ApiError("upstream said no", 502),
      lang: undefined,
      want: "upstream said no",
    },
    {
      name: "error object of a stream event",
      error: { message: "20 calls", type: "invalid_request_error", code: "tool_limit_reached" },
      lang: undefined,
      want: errorsRu.tool_limit_reached,
    },
    {
      name: "plain Error",
      error: new TypeError("Failed to fetch"),
      lang: undefined,
      want: "Failed to fetch",
    },
  ])("$name", ({ error, lang, want }) => {
    expect(errorText(error, lang)).toBe(want);
  });

  it.each([undefined, null, 42, {}])("gives a generic text for %s", (value) => {
    expect(errorText(value)).toBe(errorsRu.unknown);
    expect(errorText(value, "en")).toBe(errorsEn.unknown);
  });

  it.each(["ru", "en"] as const)(
    "the %s dictionary has a non-empty text for every code",
    (lang) => {
      const dict = lang === "ru" ? errorsRu : errorsEn;
      for (const code of ERROR_CODES) expect(dict[code], code).toMatch(/\S/);
    },
  );
});
