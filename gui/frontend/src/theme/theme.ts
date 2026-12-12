// The theme follows macOS unless the user picked one; the choice lives in localStorage of the page.
export type ThemeChoice = "system" | "light" | "dark";

const STORAGE_KEY = "llmhub.theme";

export function savedTheme(storage: Storage = localStorage): ThemeChoice {
  const value = storage.getItem(STORAGE_KEY);
  return value === "light" || value === "dark" ? value : "system";
}

export function applyTheme(choice: ThemeChoice, root: HTMLElement = document.documentElement) {
  if (choice === "system") delete root.dataset.theme;
  else root.dataset.theme = choice;
}

export function setTheme(choice: ThemeChoice, storage: Storage = localStorage) {
  if (choice === "system") storage.removeItem(STORAGE_KEY);
  else storage.setItem(STORAGE_KEY, choice);
  applyTheme(choice);
}
