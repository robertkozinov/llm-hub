import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import { server } from "../mocks/server";
import { ApiError } from "./client";
import { streamEvents } from "./sse";
import type { ChatEvent } from "./types";

// The turn with a call waiting for approval, from docs/api.md section 5.
const EXAMPLE = `data: {"type":"message.start","message_id":102}
data: {"type":"delta","reasoning":"Нужно создать issue…"}
data: {"type":"message.end","message_id":102,"finish_reason":"tool_calls","usage":{"prompt_tokens":900,"completion_tokens":60,"total_tokens":960}}
data: {"type":"tool_call","tool_call_id":55,"server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
data: {"type":"approval_required","tool_call_id":55,"server":"github","tool":"create_issue","arguments":{"title":"Tests fail"}}
: keep-alive
data: {"type":"tool_result","tool_call_id":55,"status":"ok","content":[{"type":"text","text":"Issue #12 created"}]}
data: {"type":"message.start","message_id":104}
data: {"type":"delta","content":"Готово: "}
data: {"type":"delta","content":"issue #12."}
data: {"type":"message.end","message_id":104,"finish_reason":"stop","usage":{"prompt_tokens":1000,"completion_tokens":8,"total_tokens":1008}}
data: {"type":"done"}
`;

const EXPECTED: ChatEvent[] = EXAMPLE.split("\n")
  .filter((line) => line.startsWith("data: "))
  .map((line) => JSON.parse(line.slice("data: ".length)) as ChatEvent);

const PATH = "/api/conversations/15/messages";

function streamOf(chunks: string[]): HttpResponse<ReadableStream> {
  const encoder = new TextEncoder();
  const body = new ReadableStream({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(encoder.encode(chunk));
      controller.close();
    },
  });
  return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
}

/** Splits text into pieces of n characters: a line, even a multibyte letter, may be cut anywhere. */
function pieces(text: string, n: number): string[] {
  const out: string[] = [];
  for (let i = 0; i < text.length; i += n) out.push(text.slice(i, i + n));
  return out;
}

async function collect(gen: AsyncGenerator<ChatEvent>): Promise<ChatEvent[]> {
  const events: ChatEvent[] = [];
  for await (const e of gen) events.push(e);
  return events;
}

describe("streamEvents", () => {
  it.each([
    { name: "one chunk", chunks: [EXAMPLE] },
    { name: "a chunk per line", chunks: EXAMPLE.split(/(?<=\n)/) },
    { name: "chunks of 7 characters", chunks: pieces(EXAMPLE, 7) },
    { name: "CRLF line ends", chunks: [EXAMPLE.replaceAll("\n", "\r\n")] },
  ])("yields the events of the stream in order: $name", async ({ chunks }) => {
    server.use(http.post(PATH, () => streamOf(chunks)));

    const events = await collect(
      streamEvents(PATH, { content: "hi" }, new AbortController().signal),
    );

    expect(events).toEqual(EXPECTED);
  });

  it("posts the body as JSON", async () => {
    let body: unknown;
    server.use(
      http.post(PATH, async ({ request }) => {
        body = await request.json();
        return streamOf(['data: {"type":"done"}\n']);
      }),
    );

    await collect(streamEvents(PATH, { content: "привет" }, new AbortController().signal));

    expect(body).toEqual({ content: "привет" });
  });

  it("fails when the stream ends without done", async () => {
    const cut = EXAMPLE.split("\n").slice(0, 3).join("\n") + "\n";
    server.use(http.post(PATH, () => streamOf([cut])));
    const seen: ChatEvent[] = [];

    const err = await (async () => {
      for await (const e of streamEvents(PATH, { content: "hi" }, new AbortController().signal)) {
        seen.push(e);
      }
    })().catch((e: unknown) => e);

    expect(seen).toEqual(EXPECTED.slice(0, 3));
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe("stream_interrupted");
  });

  it("stops reading when the signal is aborted", async () => {
    const encoder = new TextEncoder();
    server.use(
      http.post(PATH, () => {
        // The first event, then the core keeps the turn open (waits for a decision).
        const body = new ReadableStream({
          start(controller) {
            controller.enqueue(encoder.encode(`data: ${JSON.stringify(EXPECTED[0])}\n`));
          },
        });
        return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
      }),
    );
    const stop = new AbortController();
    const seen: ChatEvent[] = [];

    const err = await (async () => {
      for await (const e of streamEvents(PATH, { content: "hi" }, stop.signal)) {
        seen.push(e);
        stop.abort();
      }
    })().catch((e: unknown) => e);

    expect(seen).toEqual([EXPECTED[0]]);
    expect(err).toMatchObject({ name: "AbortError" });
  });

  it("closes the request when iteration stops early", async () => {
    const encoder = new TextEncoder();
    let closed = false;
    server.use(
      http.post(PATH, () => {
        const body = new ReadableStream({
          start(controller) {
            controller.enqueue(encoder.encode(`data: ${JSON.stringify(EXPECTED[0])}\n`));
          },
          cancel() {
            closed = true;
          },
        });
        return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
      }),
    );

    for await (const e of streamEvents(PATH, { content: "hi" }, new AbortController().signal)) {
      expect(e).toEqual(EXPECTED[0]);
      break;
    }

    await vi.waitFor(() => expect(closed).toBe(true));
  });

  it("fails on a data line that is not JSON", async () => {
    server.use(http.post(PATH, () => streamOf([EXAMPLE.split("\n")[0] + "\n", "data: {broken\n"])));
    const seen: ChatEvent[] = [];

    const err = await (async () => {
      for await (const e of streamEvents(PATH, { content: "hi" }, new AbortController().signal)) {
        seen.push(e);
      }
    })().catch((e: unknown) => e);

    expect(seen).toEqual([EXPECTED[0]]);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).code).toBe("stream_interrupted");
  });

  it("throws ApiError for an error before the stream", async () => {
    server.use(
      http.post(PATH, () =>
        HttpResponse.json(
          {
            error: {
              message: "a turn is already running",
              type: "invalid_request_error",
              code: "conversation_busy",
            },
          },
          { status: 409 },
        ),
      ),
    );

    const err = await collect(
      streamEvents(PATH, { content: "hi" }, new AbortController().signal),
    ).catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, code: "conversation_busy" });
  });
});
