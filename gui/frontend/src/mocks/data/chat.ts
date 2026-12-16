// What figures 5–8 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type {
  Conversation,
  ConversationDetail,
  McpContent,
  ToolArguments,
  Usage,
} from "../../api/types";

export const conversations: Conversation[] = [
  {
    id: 1,
    title: "REST и gRPC",
    model: "anthropic/claude-sonnet-4-5",
    skill_id: 1,
    source: "gui",
    created_at: "2026-12-12T09:00:00Z",
    updated_at: "2026-12-12T09:20:00Z",
  },
  {
    id: 2,
    title: "Архитектура курсового проекта",
    model: "anthropic/claude-sonnet-4-5",
    skill_id: null,
    source: "gui",
    created_at: "2026-12-11T15:00:00Z",
    updated_at: "2026-12-11T16:00:00Z",
  },
  {
    id: 3,
    title: "Рефакторинг на Go",
    model: "ollama/qwen2.5-coder:7b",
    skill_id: 2,
    source: "cli",
    created_at: "2026-12-10T12:00:00Z",
    updated_at: "2026-12-10T12:30:00Z",
  },
  {
    id: 4,
    title: "Перевод README",
    model: "openai/gpt-4o-mini",
    skill_id: 3,
    source: "gui",
    created_at: "2026-12-09T08:00:00Z",
    updated_at: "2026-12-09T08:05:00Z",
  },
];

const restAndGrpc = conversations[0] as Conversation;

/** The text docs/api.md gives the model: 1229 bytes, «1,2 КБ» on the tool call row. */
const apiDoc = "# API\n".padEnd(1229, ".");

/** Figure 6: one tool call and an answer with a code block. */
export const conversationDetails: Record<number, ConversationDetail> = {
  1: {
    ...restAndGrpc,
    messages: [
      {
        id: 101,
        role: "user",
        message: {
          role: "user",
          content: "объясни разницу между REST и gRPC, у нас в docs/api.md описан текущий API",
        },
        created_at: "2026-12-12T09:00:00Z",
      },
      {
        id: 102,
        role: "assistant",
        message: {
          role: "assistant",
          content: null,
          tool_calls: [
            {
              id: "call_1",
              type: "function",
              function: { name: "filesystem__read_file", arguments: '{"path":"docs/api.md"}' },
            },
          ],
        },
        mcp_calls: [
          {
            id: 55,
            tool_call_id: "call_1",
            server: "filesystem",
            tool: "read_file",
            arguments: { path: "docs/api.md" },
            status: "ok",
            decision: "auto",
            result: [{ type: "text", text: apiDoc }],
            created_at: "2026-12-12T09:00:02Z",
          },
        ],
        created_at: "2026-12-12T09:00:02Z",
      },
      {
        id: 103,
        role: "tool",
        message: { role: "tool", tool_call_id: "call_1", content: apiDoc },
        created_at: "2026-12-12T09:00:03Z",
      },
      {
        id: 104,
        role: "assistant",
        message: {
          role: "assistant",
          content:
            "В вашем документе описан REST API: ресурсы `/orders` и `/users`, обмен в JSON поверх HTTP/1.1. Это удобно для отладки и публичных клиентов.\n\n" +
            "**gRPC** работает поверх HTTP/2 и передаёт сообщения в бинарном формате Protobuf. Контракт описывается в .proto-файле, из него генерируется код клиента и сервера:\n\n" +
            "```proto\nservice Orders {\n  rpc Watch(OrderFilter) returns (stream Order);\n}\n```\n\n" +
            "Для внутреннего взаимодействия сервисов gRPC быстрее и строже, для внешнего API разумно оставить REST.",
        },
        mcp_calls: [],
        created_at: "2026-12-12T09:00:10Z",
      },
    ],
  },
};

/** Prompt tokens of the last answer in chat 1: 12% of claude-sonnet's 200k context (figure 6). */
export const figure6PromptTokens = 24_000;

// --- Turns the mock core plays back for a sent message ---

export interface ScriptedCall {
  server: string;
  tool: string;
  arguments: ToolArguments;
  /** The tool has permission "ask": the turn waits for the user's decision. */
  ask?: boolean;
  result: McpContent[];
}

/** One answer of the model: its text in pieces as they stream, then its tool calls. */
export interface ScriptedReply {
  reasoning?: string;
  /** The model thinks until the client leaves: a turn caught in progress for a snapshot. */
  hold?: boolean;
  content?: string[];
  calls?: ScriptedCall[];
  usage: Usage;
}

export interface Script {
  replies: ScriptedReply[];
}

function usage(prompt_tokens: number, completion_tokens: number): Usage {
  return { prompt_tokens, completion_tokens, total_tokens: prompt_tokens + completion_tokens };
}

/** Figure 8: the file is read, then a write waits for approval — step 2, 4,1 thousand tokens. */
export const figure8Message = "добавь в docs/api.md раздел про эндпоинт /orders/watch";

/** Figure 8's chat: the snapshot creates it through the API with this title and model. */
export const figure8Chat = { title: "Обновить документацию API", model: "ollama/qwen2.5-coder:7b" };

/** A turn that stays at «думает…»: the snapshot of the turn's line. */
export const thinkingMessage = "сравни REST и gRPC по задержке";

export const scripts: Record<string, Script> = {
  [thinkingMessage]: {
    replies: [
      {
        reasoning: "Нужно сравнить задержку: HTTP/1.1 и JSON против HTTP/2 и Protobuf.",
        hold: true,
        usage: usage(0, 0),
      },
    ],
  },
  [figure8Message]: {
    replies: [
      {
        calls: [
          {
            server: "filesystem",
            tool: "read_file",
            arguments: { path: "docs/api.md" },
            result: [{ type: "text", text: apiDoc }],
          },
        ],
        usage: usage(9_000, 60),
      },
      {
        content: [
          "Прочитал документ. Добавлю раздел после описания `/orders`, ",
          "сохранив формат остальных эндпоинтов.",
        ],
        calls: [
          {
            server: "filesystem",
            tool: "write_file",
            arguments: {
              path: "docs/api.md",
              edits: [
                {
                  oldText: "## /orders",
                  newText:
                    "## /orders\n## /orders/watch\nПотоковая подписка на изменения заказов (gRPC stream).",
                },
              ],
            },
            ask: true,
            result: [{ type: "text", text: "Successfully wrote to docs/api.md" }],
          },
        ],
        // 31% of qwen2.5-coder:7b's 32k context
        usage: usage(10_158, 4_040),
      },
      {
        content: ["Готово: раздел `/orders/watch` добавлен в docs/api.md."],
        usage: usage(10_400, 20),
      },
    ],
  },
};

export const defaultScript: Script = {
  replies: [{ content: ["Это ответ ", "мок-сервера."], usage: usage(1_200, 6) }],
};
