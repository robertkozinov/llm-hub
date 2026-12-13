import path from "node:path";
import { expect, test } from "@playwright/test";

const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

for (const scheme of ["light", "dark"] as const) {
  test(`MCP catalog, ${scheme} theme (figure 12)`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/mcp");
    await expect(
      page.getByRole("list", { name: "Рекомендованные" }).getByRole("listitem"),
    ).toHaveCount(4);
    await expect(page.getByText("Остальные серверы — через поиск по названию.")).toBeVisible();

    await page.mouse.move(950, 600); // no hover in the figure
    await page.screenshot({ path: path.join(screens, `mcp-catalog-${scheme}.png`) });
  });

  test(`MCP connected, ${scheme} theme (figure 13)`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/mcp");
    await page.getByRole("radio", { name: "Подключённые" }).click();
    await page.getByText("filesystem", { exact: true }).click();
    await expect(page.getByRole("button", { name: "get_file_info" })).toBeVisible();

    await page.mouse.move(950, 600);
    await page.screenshot({ path: path.join(screens, `mcp-connected-${scheme}.png`) });
  });
}
