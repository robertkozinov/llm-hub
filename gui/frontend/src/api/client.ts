// The page talks only to its own origin: the Go side of the app forwards /api and /v1 to
// llmhub serve with the service password, and answers /app itself.
import type { ApiErrorBody, List } from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly param?: string;

  constructor(message: string, status: number, code?: string, param?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.param = param;
  }
}

/**
 * The integrations service is down: nothing on the models and MCP screens can work, so a
 * banner takes the screen. Only for errors of queries; a failed action is an error line next to it.
 */
export function isUnavailable(...errors: unknown[]): boolean {
  return errors.some((e) => e instanceof ApiError && e.code === "integrations_unavailable");
}

export type ApiInit = RequestInit & { json?: unknown };

/** Absolute URL of a same-origin path; fetch outside a page (tests) has no base of its own. */
export function apiUrl(path: string): string {
  return new URL(path, document.baseURI).toString();
}

/**
 * The Go side answers /api and /app only with this header: a page of another site cannot set
 * it on a request to 127.0.0.1 without a CORS preflight, which is never allowed.
 */
export const GUI_HEADER = "X-LLMHub-GUI";

export function requestInit({ json, headers, ...init }: ApiInit = {}): RequestInit {
  const all = new Headers(headers);
  all.set(GUI_HEADER, "1");
  if (json === undefined) return { ...init, headers: all };
  all.set("Content-Type", "application/json");
  return { ...init, headers: all, body: JSON.stringify(json) };
}

/** The error of a failed answer: OpenAI format when the core or the Go side gave one. */
export async function errorFrom(res: Response): Promise<ApiError> {
  const text = await res.text();
  try {
    const { error } = JSON.parse(text) as ApiErrorBody;
    if (error && typeof error.message === "string") {
      return new ApiError(error.message, res.status, error.code, error.param);
    }
  } catch {
    // not JSON: the text itself is the message
  }
  return new ApiError(text || res.statusText || `HTTP ${res.status}`, res.status);
}

export async function api<T>(path: string, init?: ApiInit): Promise<T> {
  const res = await fetch(apiUrl(path), requestInit(init));
  if (!res.ok) throw await errorFrom(res);
  if (res.status === 204 || res.status === 202) {
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  }
  return (await res.json()) as T;
}

/** A list route: the items of {"data": [...]}. */
export async function apiList<T>(path: string, init?: ApiInit): Promise<T[]> {
  const { data } = await api<List<T>>(path, init);
  return data;
}
