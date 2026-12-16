// The chat stream is a POST answered with text/event-stream (api.md section 5). EventSource
// only does GET, so the stream is read from fetch by hand.
import { ApiError, apiUrl, errorFrom, requestInit } from "./client";
import type { ChatEvent } from "./types";

/**
 * Yields the events of one turn and returns after `done`. A stream that ends without `done`
 * (serve stopped, connection lost) throws ApiError with code "stream_interrupted"; an error
 * before the stream starts throws the core's ApiError. Aborting the signal stops the turn.
 */
export async function* streamEvents(
  path: string,
  body: unknown,
  signal: AbortSignal,
): AsyncGenerator<ChatEvent> {
  const res = await fetch(
    apiUrl(path),
    requestInit({ method: "POST", json: body, headers: { Accept: "text/event-stream" }, signal }),
  );
  if (!res.ok) throw await errorFrom(res);
  if (!res.body) throw new ApiError("the answer has no body", res.status, "stream_interrupted");

  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  let ended = false;
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) {
        ended = true;
        break;
      }
      buffer += value;
      const lines = buffer.split(/\r?\n/);
      buffer = lines.pop() ?? "";
      for (const line of lines) {
        const event = parseLine(line);
        if (!event) continue;
        yield event;
        if (event.type === "done") return;
      }
    }
    const last = parseLine(buffer);
    if (last) {
      yield last;
      if (last.type === "done") return;
    }
  } finally {
    // The caller stopped iterating, or the turn is done while the connection is still open:
    // close it, so the core does not keep a turn nobody reads.
    if (!ended) await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
  throw new ApiError("the stream ended before the turn was done", res.status, "stream_interrupted");
}

/** One line of the stream: `data: <JSON>`; comments (`: keep-alive`) and blank lines are skipped. */
function parseLine(line: string): ChatEvent | null {
  if (!line.startsWith("data:")) return null;
  const json = line.slice(line.startsWith("data: ") ? 6 : 5);
  try {
    return JSON.parse(json) as ChatEvent;
  } catch {
    throw new ApiError("the stream sent a line that is not JSON", 200, "stream_interrupted");
  }
}
