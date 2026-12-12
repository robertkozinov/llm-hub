// What figures 9, 10 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { Provider, Status } from "../../api/types";

export const providers: Provider[] = [
  {
    code: "openai",
    name: "OpenAI",
    kind: "cloud",
    base_url: "https://api.openai.com/v1",
    builtin: true,
    key: "set",
    models: 24,
  },
  {
    code: "anthropic",
    name: "Anthropic",
    kind: "cloud",
    base_url: "https://api.anthropic.com/v1",
    builtin: true,
    key: "set",
    models: 9,
  },
  {
    code: "google",
    name: "Google Gemini",
    kind: "cloud",
    base_url: "https://generativelanguage.googleapis.com/v1beta/openai",
    builtin: true,
    key: "missing",
    models: 0,
  },
  {
    code: "ollama",
    name: "Ollama",
    kind: "local",
    base_url: "http://127.0.0.1:11434/v1",
    builtin: true,
    key: "not_needed",
    models: 3,
  },
];

export const status: Status = {
  pid: 4242,
  data_dir: "/Users/me/Library/Application Support/LLM Hub",
  providers,
  request_log: { dropped: 0 },
};
