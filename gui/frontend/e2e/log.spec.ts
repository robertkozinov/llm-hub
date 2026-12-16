import path from "node:path";
import { expect, test } from "@playwright/test";

const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

// Figure 15 shows the week up to Sunday 13 December in Moscow: bars from пн to вс.
test.use({ timezoneId: "Europe/Moscow" });

test("log, dark theme (figure 15)", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-12-13T15:00:00+03:00"));
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/log");
  await expect(page.getByRole("group", { name: "Запросов" })).toContainText("248");
  await expect(
    page.getByRole("list", { name: "Запросы по дням" }).getByRole("listitem"),
  ).toHaveCount(7);
  await expect(page.getByRole("table", { name: "Запросы" }).getByRole("row").nth(1)).toContainText(
    "14:32",
  );

  await page.screenshot({ path: path.join(screens, "log-dark.png") });
});
