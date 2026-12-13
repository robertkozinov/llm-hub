// Chats and the agent loop (task G1 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type {
  ChatEvent,
  ContentPart,
  Conversation,
  ConversationDetail,
  ConversationPatch,
  McpCall,
  MessageContent,
  NewConversation,
  StoredMessage,
  ToolDecision,
} from "../../api/types";
import {
  conversationDetails,
  conversations,
  defaultScript,
  scripts,
  type Script,
} from "../data/chat";
import { apiError, list, noContent } from "./respond";

const notFound = () => apiError(404, "conversation_not_found", "conversation not found");

/** The text the user typed: the content itself or its first text part. */
function typedText(content: MessageContent): string {
  if (typeof content === "string") return content;
  const first = content.find((p): p is Extract<ContentPart, { type: "text" }> => p.type === "text");
  return first?.text ?? "";
}

/** A text/event-stream fed while the turn goes on; closing it from the client ends the turn. */
function liveStream(events: (signal: AbortSignal) => AsyncGenerator<ChatEvent>) {
  const encoder = new TextEncoder();
  const closed = new AbortController();
  let iterator: AsyncGenerator<ChatEvent> | undefined;
  const body = new ReadableStream<Uint8Array>({
    start() {
      iterator = events(closed.signal);
    },
    async pull(controller) {
      const next = await iterator?.next();
      if (!next || next.done) {
        controller.close();
        return;
      }
      controller.enqueue(encoder.encode(`data: ${JSON.stringify(next.value)}\n`));
    },
    cancel() {
      closed.abort();
    },
  });
  return new HttpResponse(body, { headers: { "Content-Type": "text/event-stream" } });
}

/**
 * The core's chats in memory: chats created and messages sent are kept, so the mock (npm run
 * dev:mock, Playwright) behaves like the core across screens. Each call makes a separate core;
 * tests take a fresh one with server.use(...createChatCore().handlers).
 */
export function createChatCore(): { handlers: HttpHandler[] } {
  const chats: Conversation[] = structuredClone(conversations);
  const details = new Map<number, ConversationDetail>(
    Object.values(structuredClone(conversationDetails)).map((d) => [d.id, d]),
  );
  const decisions = new Map<number, (d: ToolDecision) => void>();
  let nextChat = 100;
  let nextMessage = 200;
  let nextCall = 60;

  const find = (id: unknown) => chats.find((c) => String(c.id) === id);
  const detailOf = (c: Conversation): ConversationDetail => {
    const d = details.get(c.id) ?? { ...c, messages: [] };
    details.set(c.id, d);
    return { ...d, ...c };
  };
  const touch = (c: Conversation) => {
    c.updated_at = new Date().toISOString();
    chats.splice(chats.indexOf(c), 1);
    chats.unshift(c);
  };
  const store = (c: Conversation, m: Omit<StoredMessage, "id" | "created_at">) => {
    const message: StoredMessage = {
      ...m,
      id: nextMessage++,
      created_at: new Date().toISOString(),
    };
    detailOf(c);
    details.get(c.id)?.messages.push(message);
    return message;
  };

  function waitForDecision(id: number, signal: AbortSignal): Promise<ToolDecision> {
    return new Promise((resolve) => {
      decisions.set(id, resolve);
      // The client left while the call waited: the core denies it.
      signal.addEventListener("abort", () => resolve("deny"));
    }).finally(() => decisions.delete(id)) as Promise<ToolDecision>;
  }

  async function* play(c: Conversation, script: Script, signal: AbortSignal) {
    for (const reply of script.replies) {
      const id = nextMessage;
      yield { type: "message.start", message_id: id } satisfies ChatEvent;
      if (reply.reasoning) yield { type: "delta", reasoning: reply.reasoning } satisfies ChatEvent;
      if (reply.hold) {
        await new Promise((resolve) => signal.addEventListener("abort", resolve));
        return;
      }
      for (const piece of reply.content ?? []) {
        yield { type: "delta", content: piece } satisfies ChatEvent;
      }
      const calls: McpCall[] = (reply.calls ?? []).map((call) => ({
        id: nextCall++,
        tool_call_id: `call_${nextCall}`,
        server: call.server,
        tool: call.tool,
        arguments: call.arguments,
        status: "pending",
        decision: null,
        result: null,
        created_at: new Date().toISOString(),
      }));
      store(c, {
        role: "assistant",
        message: {
          role: "assistant",
          content: reply.content?.join("") ?? null,
          ...(calls.length && {
            tool_calls: calls.map((call) => ({
              id: call.tool_call_id ?? "",
              type: "function" as const,
              function: {
                name: `${call.server}__${call.tool}`,
                arguments: JSON.stringify(call.arguments),
              },
            })),
          }),
        },
        mcp_calls: calls,
      });
      yield {
        type: "message.end",
        message_id: id,
        finish_reason: calls.length ? "tool_calls" : "stop",
        usage: reply.usage,
      } satisfies ChatEvent;

      for (const [i, call] of calls.entries()) {
        const scripted = reply.calls?.[i];
        if (!scripted) continue;
        const fields = {
          tool_call_id: call.id,
          server: call.server,
          tool: call.tool,
          arguments: call.arguments,
        };
        yield { type: "tool_call", ...fields } satisfies ChatEvent;
        let decision: ToolDecision | "auto" = "auto";
        if (scripted.ask) {
          yield { type: "approval_required", ...fields } satisfies ChatEvent;
          decision = await waitForDecision(call.id, signal);
          if (signal.aborted) return;
        }
        const denied = decision === "deny";
        call.status = denied ? "denied" : "ok";
        call.decision = decision;
        call.result = denied
          ? [{ type: "text", text: "The user denied the call." }]
          : scripted.result;
        store(c, {
          role: "tool",
          message: {
            role: "tool",
            tool_call_id: call.tool_call_id ?? undefined,
            content: call.result.map((p) => p.text ?? JSON.stringify(p)).join("\n"),
          },
        });
        yield {
          type: "tool_result",
          tool_call_id: call.id,
          status: call.status,
          content: call.result,
        } satisfies ChatEvent;
      }
    }
    yield { type: "done" } satisfies ChatEvent;
  }

  const handlers: HttpHandler[] = [
    http.get("/api/conversations", () => list(chats)),
    http.post("/api/conversations", async ({ request }) => {
      const body = (await request.json()) as NewConversation;
      const now = new Date().toISOString();
      const c: Conversation = {
        id: nextChat++,
        title: body.title || null,
        model: body.model,
        skill_id: body.skill_id ?? null,
        source: body.source ?? "gui",
        created_at: now,
        updated_at: now,
      };
      chats.unshift(c);
      return HttpResponse.json(c, { status: 201 });
    }),
    http.get("/api/conversations/:id", ({ params }) => {
      const c = find(params.id);
      return c ? HttpResponse.json(detailOf(c)) : notFound();
    }),
    http.patch("/api/conversations/:id", async ({ params, request }) => {
      const c = find(params.id);
      if (!c) return notFound();
      const { title, ...patch } = (await request.json()) as ConversationPatch;
      Object.assign(c, patch, title === undefined ? {} : { title: title || null });
      touch(c);
      return HttpResponse.json(c);
    }),
    http.delete("/api/conversations/:id", ({ params }) => {
      const c = find(params.id);
      if (!c) return notFound();
      chats.splice(chats.indexOf(c), 1);
      details.delete(c.id);
      return noContent();
    }),
    http.post("/api/conversations/:id/messages", async ({ params, request }) => {
      const c = find(params.id);
      if (!c) return notFound();
      const { content } = (await request.json()) as { content?: MessageContent };
      if (!content || content.length === 0) {
        return apiError(400, "invalid_parameter", "content must not be empty", "content");
      }
      const script = scripts[typedText(content)] ?? defaultScript;
      store(c, { role: "user", message: { role: "user", content } });
      touch(c);
      return liveStream((signal) => play(c, script, signal));
    }),
    http.post("/api/tool-calls/:id/decision", async ({ params, request }) => {
      const resolve = decisions.get(Number(params.id));
      if (!resolve) return apiError(409, "tool_call_not_pending", "the call is not pending");
      const { decision } = (await request.json()) as { decision: ToolDecision };
      if (!["once", "always", "deny"].includes(decision)) {
        return apiError(400, "invalid_parameter", "unknown decision", "decision");
      }
      resolve(decision);
      return noContent();
    }),
  ];
  return { handlers };
}

export const { handlers } = createChatCore();
