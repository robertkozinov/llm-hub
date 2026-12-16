import { HttpResponse } from "msw";

/** A list answer of the core: {"data": [...]}. */
export function list<T>(data: T[]) {
  return HttpResponse.json({ data });
}

/** An error in the core's format (api.md section 1). */
export function apiError(status: number, code: string, message: string, param?: string) {
  const type = status >= 500 ? "api_error" : "invalid_request_error";
  return HttpResponse.json(
    { error: { message, type, code, ...(param ? { param } : {}) } },
    { status },
  );
}

export function noContent() {
  return new HttpResponse(null, { status: 204 });
}

/** A text/event-stream of the given events, one `data:` line each, as the core sends them. */
export function eventStream(events: unknown[]) {
  const encoder = new TextEncoder();
  const body = new ReadableStream({
    start(controller) {
      for (const e of events) controller.enqueue(encoder.encode(`data: ${JSON.stringify(e)}\n`));
      controller.close();
    },
  });
  return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
}
