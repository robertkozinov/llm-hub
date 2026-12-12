import path from "node:path";
import { expect, test, type Page } from "@playwright/test";

/** Next to the other snapshots (shell.spec.ts); a spec may not import another spec. */
const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

const schemes = ["dark", "light"] as const;

async function openProviders(page: Page, scheme: (typeof schemes)[number]) {
  await page.emulateMedia({ colorScheme: scheme });
  await page.goto("/providers");
  await expect(page.getByRole("heading", { level: 1, name: "Провайдеры" })).toBeVisible();
  await expect(page.getByText("Ollama")).toBeVisible();
}

for (const scheme of schemes) {
  test(`providers, ${scheme} theme (figure 9)`, async ({ page }) => {
    await openProviders(page, scheme);

    await page.screenshot({ path: path.join(screens, `providers-${scheme}.png`) });
  });

  test(`API key sheet, ${scheme} theme (figure 10)`, async ({ page }) => {
    await openProviders(page, scheme);

    await page.getByRole("button", { name: "Добавить ключ…" }).click();
    const sheet = page.getByRole("dialog", { name: "Добавить ключ Google Gemini" });
    // As long as the key on figure 10: «AIza» and 23 bullets.
    await sheet.getByLabel("Ключ API").fill("AIzaSyB4k-Qm7xT2pLw9vR3nC8d");
    await sheet.getByRole("button", { name: "Добавить" }).click();
    await expect(sheet.getByText("Ключ действителен · доступно 12 моделей")).toBeVisible();
    // The focus ring of figure 10 is on the field.
    await sheet.getByLabel("Ключ API").focus();

    await page.screenshot({ path: path.join(screens, `providers-key-sheet-${scheme}.png`) });
  });
}

// The grid of figure 9 in points; the figure itself is compared by eye.
test("providers grid matches figure 9", async ({ page }) => {
  await openProviders(page, "dark");

  const gateway = await page.getByRole("region", { name: "Шлюз" }).boundingBox();
  const cloud = await page.getByRole("list", { name: "Облачные" }).boundingBox();
  const local = await page.getByRole("list", { name: "Локальные" }).boundingBox();
  const openai = await page.getByRole("listitem").filter({ hasText: "OpenAI" }).boundingBox();

  if (!gateway || !cloud || !local || !openai) throw new Error("no element of figure 9");

  // The title bar of the shell is 7.5 pt taller than on the figure, so the grid is measured
  // from the card: the figure's 447…1873 × 113…239 px, lists at 313 and 623 px.
  expect(gateway.x).toBe(223);
  expect(gateway.width).toBeCloseTo(714, -1);
  expect(gateway.height).toBeCloseTo(63, 0);
  expect(cloud.y - (gateway.y + gateway.height)).toBeCloseTo(37, 0);
  expect(openai.height).toBeCloseTo(36, 0);
  expect(local.y - (cloud.y + cloud.height)).toBeCloseTo(37, 0);
  // The dot centred 18 pt and the name 34 pt from the list's edge (figure: 483 and 515 px).
  const row = page.getByRole("listitem").filter({ hasText: "OpenAI" });
  const dot = await row.locator("[data-provider]").boundingBox();
  const name = await row.getByText("OpenAI").boundingBox();
  if (!dot || !name) throw new Error("no dot or name in the OpenAI row");
  expect(dot.x + dot.width / 2 - cloud.x).toBeCloseTo(18, 0);
  expect(name.x - cloud.x).toBeCloseTo(34, 0);
});
