import path from "node:path";
import { expect, test } from "@playwright/test";

/** Snapshots go next to the mockups' names in gui/e2e/screens for the visual comparison. */
export const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

for (const scheme of ["dark", "light"] as const) {
  test(`shell, ${scheme} theme (figure ${scheme === "dark" ? 6 : 7})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/chat/1");
    await expect(page.getByRole("heading", { level: 1, name: "REST и gRPC" })).toBeVisible();
    await expect(page.getByRole("list", { name: "Недавние" }).getByRole("link")).toHaveCount(4);

    await page.screenshot({ path: path.join(screens, `shell-${scheme}.png`) });
  });
}

// The grid of figure 6 in points; the figure itself is compared by eye.
test("shell grid matches figure 6", async ({ page }) => {
  await page.goto("/chat/1");
  await expect(page.getByRole("heading", { level: 1, name: "REST и gRPC" })).toBeVisible();

  const header = await page.locator("header").boundingBox();
  const nav = await page.getByRole("navigation", { name: "Разделы" }).boundingBox();
  const title = await page.getByRole("heading", { level: 1 }).boundingBox();
  const providers = await page.getByRole("link", { name: "Провайдеры" }).boundingBox();

  expect(header).toMatchObject({ x: 0, y: 0, height: 45 });
  expect(nav).toMatchObject({ x: 0, y: 45, width: 201 });
  expect(title?.x).toBe(123);
  expect(providers).toMatchObject({ x: 11, height: 28 });
  expect(providers?.y).toBe(242.5);
});
