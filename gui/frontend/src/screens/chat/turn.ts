// The chat feed as one list of items: the stored history turns into the same items as the
// events of a live turn, so both are drawn by one component.
import type {
  ChatEvent,
  McpCall,
  McpContent,
  MessageContent,
  StoredMessage,
  ToolArguments,
  ToolResultStatus,
  Usage,
} from "../../api/types";
import { errorText } from "../../i18n";

export type Attachment = { name: string; kind: "text" | "image" };

export type FeedItem =
  | { kind: "user"; key: string; text: string; attachments: Attachment[] }
  | {
      kind: "assistant";
      key: string;
      text: string;
      reasoning: string;
      /** The answer is complete: its code blocks are closed and worth highlighting. */
      settled: boolean;
    }
  | {
      kind: "tool";
      key: string;
      callId: number;
      server: string;
      tool: string;
      arguments: ToolArguments;
      status: ToolResultStatus | "pending";
      result: McpContent[] | null;
      /** Set while the call waits for the user: its number among the turn's calls. */
      approvalStep: number | null;
    }
  | {
      kind: "error";
      key: string;
      text: string;
      /** What the provider said, when the dictionary text hides it. */
      detail?: string;
      hint?: string;
    };

/** A file sent with a message travels as a text part in this wrapper (images as image_url). */
export function fileText(name: string, text: string): string {
  return `<file name="${name.replaceAll('"', "'")}">\n${text}\n</file>`;
}

const FILE_PART = /^<file name="([^"]*)">\n/;

export function userItem(key: string, content: MessageContent): FeedItem {
  if (typeof content === "string") return { kind: "user", key, text: content, attachments: [] };
  const typed: string[] = [];
  const attachments: Attachment[] = [];
  for (const part of content) {
    if (part.type === "image_url") {
      attachments.push({ name: "картинка", kind: "image" });
      continue;
    }
    const file = FILE_PART.exec(part.text);
    if (file) attachments.push({ name: file[1] ?? "", kind: "text" });
    else typed.push(part.text);
  }
  return { kind: "user", key, text: typed.join("\n"), attachments };
}

/** Reasoning as providers store it: a `reasoning` string or reasoning_details with text. */
function storedReasoning(message: StoredMessage["message"]): string {
  if (typeof message.reasoning === "string") return message.reasoning;
  return (message.reasoning_details ?? [])
    .map((d) => (d && typeof d === "object" && "text" in d ? String(d.text) : ""))
    .join("");
}

function toolItem(call: McpCall): FeedItem {
  return {
    kind: "tool",
    key: `call-${call.id}`,
    callId: call.id,
    server: call.server,
    tool: call.tool,
    arguments: call.arguments,
    status: call.status,
    result: call.result,
    approvalStep: null,
  };
}

export function historyItems(messages: StoredMessage[]): FeedItem[] {
  const items: FeedItem[] = [];
  for (const m of messages) {
    if (m.role === "user" && m.message.content !== null) {
      items.push(userItem(`m-${m.id}`, m.message.content));
    } else if (m.role === "assistant") {
      const content = m.message.content;
      const text =
        typeof content === "string"
          ? content
          : (content ?? []).map((p) => (p.type === "text" ? p.text : "")).join("");
      const reasoning = storedReasoning(m.message);
      if (text || reasoning)
        items.push({ kind: "assistant", key: `m-${m.id}`, text, reasoning, settled: true });
      for (const call of m.mcp_calls ?? []) items.push(toolItem(call));
    }
  }
  return items;
}

/** What a live turn adds to the feed and what it tells the status line. */
export interface Turn {
  items: FeedItem[];
  running: boolean;
  /** Tool calls made in this turn: «шаг N» of the approval card. */
  calls: number;
  /** Tokens the model generated in this turn. */
  completionTokens: number;
  usage: Usage | null;
  /** Date.now() when the message was sent: the turn's line counts seconds from it. */
  startedAt: number;
}

export const idleTurn: Turn = {
  items: [],
  running: false,
  calls: 0,
  completionTokens: 0,
  usage: null,
  startedAt: 0,
};

/** What the model is busy with while a turn runs, for the line under the feed. */
export type Activity =
  | { kind: "thinking" }
  | { kind: "writing" }
  | { kind: "calling"; server: string; tool: string }
  | { kind: "approval" };

export function activity(turn: Turn): Activity | null {
  if (!turn.running) return null;
  if (turn.items.some((it) => it.kind === "tool" && it.approvalStep !== null)) {
    return { kind: "approval" };
  }
  const last = turn.items.at(-1);
  if (last?.kind === "tool" && last.status === "pending") {
    return { kind: "calling", server: last.server, tool: last.tool };
  }
  // Reasoning alone is still thinking; an ended answer means the next step has not begun.
  if (last?.kind === "assistant" && last.text && !last.settled) return { kind: "writing" };
  return { kind: "thinking" };
}

function updateTool(items: FeedItem[], id: number, patch: Partial<FeedItem & { kind: "tool" }>) {
  return items.map((it) => (it.kind === "tool" && it.callId === id ? { ...it, ...patch } : it));
}

export function applyEvent(turn: Turn, event: ChatEvent, key: string): Turn {
  switch (event.type) {
    case "message.start":
      return {
        ...turn,
        items: [...turn.items, { kind: "assistant", key, text: "", reasoning: "", settled: false }],
      };
    case "delta": {
      const last = turn.items.at(-1);
      const open =
        last?.kind === "assistant"
          ? last
          : { kind: "assistant" as const, key, text: "", reasoning: "", settled: false };
      const next = {
        ...open,
        text: open.text + (event.content ?? ""),
        reasoning: open.reasoning + (event.reasoning ?? ""),
      };
      const rest = last?.kind === "assistant" ? turn.items.slice(0, -1) : turn.items;
      return { ...turn, items: [...rest, next] };
    }
    case "message.end":
      return {
        ...turn,
        // An answer that was only tool calls leaves nothing to show.
        items: settle(turn.items).filter(
          (it) => it.kind !== "assistant" || it.text || it.reasoning,
        ),
        usage: event.usage ?? turn.usage,
        completionTokens: turn.completionTokens + (event.usage?.completion_tokens ?? 0),
      };
    case "tool_call":
      return {
        ...turn,
        calls: turn.calls + 1,
        items: [
          ...turn.items,
          {
            kind: "tool",
            key: `call-${event.tool_call_id}`,
            callId: event.tool_call_id,
            server: event.server,
            tool: event.tool,
            arguments: event.arguments,
            status: "pending",
            result: null,
            approvalStep: null,
          },
        ],
      };
    case "approval_required":
      return {
        ...turn,
        items: updateTool(turn.items, event.tool_call_id, { approvalStep: turn.calls }),
      };
    case "tool_result":
      return {
        ...turn,
        items: updateTool(turn.items, event.tool_call_id, {
          status: event.status,
          result: event.content,
          approvalStep: null,
        }),
      };
    case "error":
      return { ...turn, items: [...turn.items, turnErrorItem(key, event.error)] };
    case "done":
      return { ...turn, running: false };
  }
}

export function errorItem(key: string, error: unknown): FeedItem {
  return { kind: "error", key, text: errorText(error) };
}

/** Codes whose message comes from the provider; others are the core's or the client's own. */
const PROVIDER_CODES = new Set([
  "unsupported_parameter",
  "invalid_value",
  "rate_limit_exceeded",
  "provider_error",
  "provider_auth_failed",
  "provider_timeout",
  "provider_unavailable",
]);

/**
 * An error of a turn. The core passes tools to models the catalog does not know, and a provider
 * without tools refuses them under a general code: its own words and a way out are shown too.
 */
export function turnErrorItem(key: string, error: unknown): FeedItem {
  const text = errorText(error);
  const { code, message, param } = (typeof error === "object" && error !== null ? error : {}) as {
    code?: unknown;
    message?: unknown;
    param?: unknown;
  };
  if (typeof code !== "string" || !PROVIDER_CODES.has(code)) return { kind: "error", key, text };
  const said = typeof message === "string" && message !== text ? message : "";
  const tools = (code === "unsupported_parameter" && param === "tools") || /tool/i.test(said);
  return {
    kind: "error",
    key,
    text,
    ...(said && { detail: said }),
    ...(tools && { hint: "Выберите другую модель или выключите MCP-серверы" }),
  };
}

function settle(items: FeedItem[]): FeedItem[] {
  return items.map((it) =>
    it.kind === "assistant" && !it.settled ? { ...it, settled: true } : it,
  );
}

/** The turn ended without `done` (stopped, cut): calls still open will not get a result here. */
export function endTurn(turn: Turn): Turn {
  return {
    ...turn,
    running: false,
    items: settle(turn.items).map((it) =>
      it.kind === "tool" && it.status === "pending"
        ? { ...it, status: "denied", approvalStep: null }
        : it,
    ),
  };
}
