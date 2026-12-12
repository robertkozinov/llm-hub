// Objects of the core API, docs/api.md sections 3–5 and 8. Where the text and the core's code
// (core/internal/server) disagree, these follow the code.

/** RFC 3339 in UTC, possibly with fractions of a second. */
export type Timestamp = string;

export interface List<T> {
  data: T[];
}

export interface ApiErrorBody {
  error: { message: string; type: string; code?: string; param?: string };
}

// --- Section 3: providers, models, log, settings ---

export type ProviderKind = "cloud" | "local";
export type KeyState = "set" | "missing" | "not_needed" | "unavailable";

export interface Provider {
  code: string;
  name: string;
  kind: ProviderKind;
  base_url: string;
  builtin: boolean;
  key: KeyState;
  /** Models of the provider in the core's database. */
  models: number;
}

export interface Status {
  pid: number;
  data_dir: string;
  providers: Provider[];
  request_log: { dropped: number };
}

export interface AddProviderKey {
  code: string;
  api_key: string;
  base_url?: string;
  no_check?: boolean;
}

export interface AddProviderKeyResult {
  code: string;
  models: number;
}

export interface Model {
  /** "<provider>/<model>", as /v1 and chats take it. */
  id: string;
  provider: string;
  name: string;
  display_name?: string;
  context_length: number | null;
  max_output: number | null;
  /** USD per 1M tokens. */
  input_price: number | null;
  output_price: number | null;
  cache_read_price: number | null;
  tool_call: boolean | null;
  reasoning: boolean | null;
  attachment: boolean | null;
  deprecated: boolean;
  favorite: boolean;
}

export interface ModelsSyncResult {
  catalog: { updated: boolean; warning?: string };
  providers: { code: string; models: number; error?: string }[];
}

export interface LogEntry {
  id: number;
  created_at: Timestamp;
  provider: string;
  model: string;
  client: string;
  stream: boolean;
  /** HTTP status; 499 — the client left before the answer. */
  status: number;
  error_code: string | null;
  prompt_tokens: number | null;
  completion_tokens: number | null;
  cost_usd: number | null;
  first_token_ms: number | null;
  latency_ms: number;
}

export type LogSummaryBy = "model" | "provider" | "client";

export interface LogSummaryRow {
  key: string;
  requests: number;
  errors: number;
  prompt_tokens: number;
  completion_tokens: number;
  /** Sum of the known costs; with unpriced_requests == requests it means "unknown", not free. */
  cost_usd: number;
  unpriced_requests: number;
  avg_latency_ms: number;
}

export interface LogSummary {
  by: LogSummaryBy;
  data: LogSummaryRow[];
}

export interface Setting {
  key: string;
  value: string | null;
  default: string | null;
  restart_required: boolean;
}

export interface GatewayToken {
  name: string;
  prefix: string;
  created_at: Timestamp;
}

// --- Section 4: MCP and local models ---

export type PackageType = "npm" | "pypi" | "remote" | "";

export interface CatalogEntry {
  registry_name: string;
  version: string;
  description: string;
  package_type: PackageType;
  is_recommended: boolean;
}

export type McpTransport = "stdio" | "http";
export type McpServerStatus = "running" | "stopped" | "error";

export interface McpServer {
  name: string;
  catalog_entry: string | null;
  transport: McpTransport;
  command_or_url: string;
  enabled: boolean;
  status: McpServerStatus;
  last_error: string | null;
  /** Number of available tools. */
  tools: number;
}

export type NewMcpServer =
  | { name: string; catalog_entry: string; env?: Record<string, string> }
  | { name: string; transport: McpTransport; command_or_url: string; env?: Record<string, string> };

export interface McpServerPatch {
  enabled?: boolean;
  env?: Record<string, string>;
}

export type ToolPermission = "ask" | "allow" | "deny";

export interface McpTool {
  name: string;
  description: string;
  input_schema: Record<string, unknown> | null;
  permission: ToolPermission;
}

export type LocalModelStatus = "downloading" | "ready" | "error";

export interface LocalModel {
  id: number;
  hf_repo: string;
  quantization: string | null;
  /** "ollama/hf.co/<repo>:<quantization>", usable once status is "ready". */
  model: string;
  status: LocalModelStatus;
  progress: number | null;
  size_bytes: number | null;
  error: string | null;
}

export interface SearchHit {
  hf_repo: string;
  quantizations: string[];
  size_bytes: number | null;
  downloads: number | null;
}

export interface NewLocalModel {
  hf_repo: string;
  quantization?: string;
}

// --- Section 5: chats, skills, the agent loop ---

export type ConversationSource = "gui" | "cli";

export interface Conversation {
  id: number;
  /** null until set; the GUI then shows the start of the first message. */
  title: string | null;
  model: string;
  skill_id: number | null;
  source: ConversationSource;
  created_at: Timestamp;
  updated_at: Timestamp;
}

export interface NewConversation {
  model: string;
  skill_id?: number | null;
  title?: string | null;
  source?: ConversationSource;
}

export interface ConversationPatch {
  title?: string;
  model?: string;
  skill_id?: number | null;
}

export interface TextPart {
  type: "text";
  text: string;
}

export interface ImagePart {
  type: "image_url";
  image_url: { url: string; detail?: string };
}

export type ContentPart = TextPart | ImagePart;
export type MessageContent = string | ContentPart[];

export interface OpenAIToolCall {
  id: string;
  type: "function";
  function: { name: string; arguments: string };
}

/** An OpenAI message as stored, with every provider field kept. */
export interface OpenAIMessage {
  role: "system" | "user" | "assistant" | "tool";
  content: MessageContent | null;
  tool_calls?: OpenAIToolCall[];
  tool_call_id?: string;
  reasoning_details?: unknown[];
  [field: string]: unknown;
}

/** MCP content as the server returned it: text, image, resource, … */
export interface McpContent {
  type: string;
  text?: string;
  [field: string]: unknown;
}

/** A JSON object, or the raw string when the model sent invalid JSON. */
export type ToolArguments = Record<string, unknown> | string;

export type ToolResultStatus = "ok" | "error" | "denied" | "timeout";
export type ToolDecision = "once" | "always" | "deny";

export interface McpCall {
  /** The core's call id: tool_call_id in stream events and {id} in the decision route. */
  id: number;
  /** The model's call id (call_…); null if the model gave none. */
  tool_call_id: string | null;
  server: string;
  tool: string;
  arguments: ToolArguments;
  status: ToolResultStatus | "pending";
  /** "auto" — decided by the allow/deny permission; null — nobody decided. */
  decision: ToolDecision | "auto" | null;
  result: McpContent[] | null;
  created_at: Timestamp;
}

export interface StoredMessage {
  id: number;
  role: OpenAIMessage["role"];
  message: OpenAIMessage;
  /** Only on assistant messages. */
  mcp_calls?: McpCall[];
  created_at: Timestamp;
}

export interface ConversationDetail extends Conversation {
  messages: StoredMessage[];
}

export interface Skill {
  id: number;
  name: string;
  description: string;
  prompt: string;
  updated_at: Timestamp;
}

export interface NewSkill {
  name: string;
  description?: string;
  prompt: string;
}

export type SkillPatch = Partial<NewSkill>;

export interface Usage {
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  [field: string]: unknown;
}

interface ToolEventFields {
  tool_call_id: number;
  server: string;
  tool: string;
  arguments: ToolArguments;
}

/** Events of POST /api/conversations/{id}/messages, one per `data:` line. */
export type ChatEvent =
  | { type: "message.start"; message_id: number }
  | { type: "delta"; content?: string; reasoning?: string }
  | { type: "message.end"; message_id: number; finish_reason: string | null; usage: Usage | null }
  | ({ type: "tool_call" } & ToolEventFields)
  | ({ type: "approval_required" } & ToolEventFields)
  | { type: "tool_result"; tool_call_id: number; status: ToolResultStatus; content: McpContent[] }
  | { type: "error"; error: { message: string; type: string; code?: string } }
  | { type: "done" };

// --- Section 8: error codes ---

/**
 * Codes of section 8, of the integrations service as the core passes them on, and of the
 * GUI's own Go side and stream reader. Providers' own codes come as plain strings.
 */
export const ERROR_CODES = [
  "invalid_api_key",
  "forbidden",
  "unknown_url",
  "method_not_allowed",
  "invalid_json",
  "request_too_large",
  "invalid_parameter",
  "internal_error",
  "invalid_model",
  "model_not_found",
  "provider_key_missing",
  "secret_store_unavailable",
  "unsupported_parameter",
  "invalid_tool_arguments",
  "invalid_value",
  "provider_auth_failed",
  "provider_timeout",
  "provider_unavailable",
  "provider_error",
  "rate_limit_exceeded",
  "gateway_shutting_down",
  "client_closed",
  "invalid_provider_code",
  "api_key_required",
  "base_url_not_allowed",
  "base_url_required",
  "invalid_base_url",
  "provider_key_rejected",
  "provider_key_not_needed",
  "provider_not_found",
  "invalid_token_name",
  "token_name_taken",
  "token_not_found",
  "integrations_unavailable",
  "integrations_timeout",
  "integrations_error",
  "mcp_server_not_found",
  "mcp_server_name_taken",
  "mcp_server_disabled",
  "mcp_tool_not_found",
  "invalid_permission",
  "local_model_not_found",
  "conversation_not_found",
  "conversation_busy",
  "skill_not_found",
  "skill_name_taken",
  "tool_call_not_found",
  "tool_call_not_pending",
  "tool_limit_reached",
  // the integrations service (integrations/, passed on by the core as is)
  "mcp_server_start_failed",
  "mcp_connect_timeout",
  "mcp_call_failed",
  "mcp_call_timeout",
  "service_stopping",
  "runtime_unavailable",
  "hf_unavailable",
  "ollama_error",
  // the GUI's Go side and stream reader
  "core_not_running",
  "llmhub_not_found",
  "gateway_start_failed",
  "gateway_stop_failed",
  "open_url_failed",
  "stream_interrupted",
  "web_session_required",
] as const;

export type ErrorCode = (typeof ERROR_CODES)[number];
