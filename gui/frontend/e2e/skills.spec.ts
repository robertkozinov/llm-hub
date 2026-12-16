import path from "node:path";
import { expect, test } from "@playwright/test";

const screens = path.resolve(import.meta.dirname, "../../e2e/screens");

// Figure 14 was drawn on 12 December in Moscow: «изменено вчера в 21:40».
test.use({ timezoneId: "Europe/Moscow" });

test("skills, light theme (figure 14)", async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-12-12T15:00:00+03:00"));
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/skills");
  // The core lists skills by name; the figure has научный-стиль open.
  await page.getByRole("button", { name: /научный-стиль$/ }).click();
  await expect(page.getByRole("textbox", { name: "Имя навыка" })).toHaveValue("научный-стиль");
  await expect(page.getByText(/изменено вчера в 21:40/)).toBeVisible();

  await page.screenshot({ path: path.join(screens, "skills-light.png") });
});
