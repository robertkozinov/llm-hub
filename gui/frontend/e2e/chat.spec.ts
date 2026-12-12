import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { figure6PromptTokens, figure8Chat, figure8Message } from "../src/mocks/data/chat";

/** Snapshots next to the mockups' names in gui/e2e/screens, compared with figures 5–8 by eye. */
const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

async function snap(page: Page, name: string) {
  // The caret blinks and would differ from shot to shot.
  await page.addStyleTag({ content: "* { caret-color: transparent !important; }" });
  await page.screenshot({ path: path.join(screens, `${name}.png`) });
}

test("new chat, dark theme (figure 5)", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/chat/new");
  await expect(page.getByText("2 провайдера · 3 локальные модели · 2 MCP-сервера")).toBeVisible();
  await expect(page.getByRole("button", { name: /claude-sonnet/ })).toBeVisible();
  await expect(page.getByRole("list", { name: "Недавние" }).getByRole("link")).toHaveCount(4);

  await snap(page, "chat-new-dark");
});

for (const [scheme, figure] of [
  ["dark", 6],
  ["light", 7],
] as const) {
  test(`conversation, ${scheme} theme (figure ${figure})`, async ({ page }) => {
    // The context of figure 6 comes from the last answer this window saw (contextUsage.ts).
    await page.addInitScript((tokens) => {
      localStorage.setItem("llmhub.context.1", String(tokens));
    }, figure6PromptTokens);
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/chat/1");
    const log = page.getByRole("log", { name: "Диалог" });
    await expect(log.getByRole("button", { name: /filesystem\.read_file/ })).toBeVisible();
    await expect(page.getByText("контекст 12%")).toBeVisible();
    // Wait for the highlighted code: a keyword span gets its colour.
    await expect(log.locator("pre span[style*='keyword']").first()).toBeVisible();

    await snap(page, `chat-${scheme}`);
  });
}

test("tool approval, dark theme (figure 8)", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/chat/new");
  await expect(page.getByRole("button", { name: /claude-sonnet/ })).toBeVisible();
  // Figure 8's chat has a name of its own: made through the API (as `llmhub chat` or a rename
  // would), then opened in the page without reloading it, so the mock core keeps it.
  const id = await page.evaluate(async (chat) => {
    const res = await fetch("/api/conversations", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-LLMHub-GUI": "1" },
      body: JSON.stringify({ ...chat, source: "gui" }),
    });
    const { id } = (await res.json()) as { id: number };
    history.pushState(null, "", `/chat/${id}`);
    dispatchEvent(new PopStateEvent("popstate"));
    return id;
  }, figure8Chat);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(figure8Chat.title);

  await page.getByRole("textbox", { name: "Сообщение" }).fill(figure8Message);
  await page.getByRole("button", { name: "Отправить" }).click();

  await expect(page.getByRole("region", { name: "Разрешить вызов инструмента?" })).toBeVisible();
  await expect(
    page.getByRole("list", { name: "Недавние" }).getByRole("link", { name: figure8Chat.title }),
  ).toHaveAttribute("href", `/chat/${id}`);
  await expect(page.getByText("контекст 31%")).toBeVisible();
  await page.mouse.move(0, 300);

  await snap(page, "chat-approval-dark");
});
