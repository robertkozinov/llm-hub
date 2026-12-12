import path from "node:path";
import { expect, test } from "@playwright/test";

const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

for (const scheme of ["dark", "light"] as const) {
  test(`models catalog, ${scheme} theme (figure 11)`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/models");
    const search = page.getByRole("searchbox", { name: "Поиск моделей" });
    const searched = page.waitForResponse((r) => r.url().includes("query=qwen+coder"));
    await search.fill("qwen coder");
    await searched;
    await search.blur(); // figure 11 has no focus ring
    await expect(page.getByRole("button", { name: "Скачать" })).toHaveCount(1);
    await expect(page.getByText("Недостаточно памяти")).toHaveCount(2);
    await page.mouse.move(950, 600); // no hover in the figure

    await page.screenshot({ path: path.join(screens, `models-${scheme}.png`) });
  });
}
