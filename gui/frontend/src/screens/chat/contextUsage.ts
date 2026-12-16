// The core keeps no usage with stored messages, so «контекст N%» of a reopened chat comes from
// the last answer this window saw, kept per chat in the page's localStorage (a number only).
const key = (conversation: number) => `llmhub.context.${conversation}`;

export function savedPromptTokens(conversation: number, storage: Storage = localStorage) {
  const value = Number(storage.getItem(key(conversation)));
  return Number.isFinite(value) && value > 0 ? value : null;
}

export function savePromptTokens(
  conversation: number,
  tokens: number,
  storage: Storage = localStorage,
) {
  storage.setItem(key(conversation), String(tokens));
}

export function forgetPromptTokens(conversation: number, storage: Storage = localStorage) {
  storage.removeItem(key(conversation));
}
