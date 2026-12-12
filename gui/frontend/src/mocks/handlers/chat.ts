// Chats and the agent loop (task G1 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type { ChatEvent, ConversationPatch, NewConversation } from "../../api/types";
import { conversationDetails, conversations } from "../data/chat";
import { apiError, eventStream, list, noContent } from "./respond";

const notFound = () => apiError(404, "conversation_not_found", "conversation not found");

function find(id: string | readonly string[] | undefined) {
  return conversations.find((c) => String(c.id) === id);
}

export const handlers: HttpHandler[] = [
  http.get("/api/conversations", () => list(conversations)),
  http.post("/api/conversations", async ({ request }) => {
    const body = (await request.json()) as NewConversation;
    const now = new Date().toISOString();
    return HttpResponse.json(
      {
        id: 100,
        title: body.title ?? null,
        model: body.model,
        skill_id: body.skill_id ?? null,
        source: body.source ?? "gui",
        created_at: now,
        updated_at: now,
      },
      { status: 201 },
    );
  }),
  http.get("/api/conversations/:id", ({ params }) => {
    const conv = find(params.id);
    if (!conv) return notFound();
    return HttpResponse.json(conversationDetails[conv.id] ?? { ...conv, messages: [] });
  }),
  http.patch("/api/conversations/:id", async ({ params, request }) => {
    const conv = find(params.id);
    if (!conv) return notFound();
    const patch = (await request.json()) as ConversationPatch;
    return HttpResponse.json({ ...conv, ...patch, updated_at: new Date().toISOString() });
  }),
  http.delete("/api/conversations/:id", ({ params }) =>
    find(params.id) ? noContent() : notFound(),
  ),
  http.post("/api/conversations/:id/messages", ({ params }) => {
    if (!find(params.id) && params.id !== "100") return notFound();
    const events: ChatEvent[] = [
      { type: "message.start", message_id: 200 },
      { type: "delta", content: "Это ответ " },
      { type: "delta", content: "мок-сервера." },
      {
        type: "message.end",
        message_id: 200,
        finish_reason: "stop",
        usage: { prompt_tokens: 1200, completion_tokens: 6, total_tokens: 1206 },
      },
      { type: "done" },
    ];
    return eventStream(events);
  }),
  http.post("/api/tool-calls/:id/decision", () => noContent()),
];
