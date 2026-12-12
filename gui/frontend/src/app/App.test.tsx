import { screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import { appInfo } from "../mocks/data/app";
import { skills } from "../mocks/data/skills";
import { server } from "../mocks/server";
import { apiError, list } from "../mocks/handlers/respond";
import { renderApp } from "../test/render";

describe("App", () => {
  it("asks to open LLM Hub from the app when the browser tab has no session", async () => {
    server.use(
      http.all("/app/*", () => apiError(401, "web_session_required", "open from the menu")),
      http.all("/api/*", () => apiError(401, "web_session_required", "open from the menu")),
    );

    renderApp("/providers");

    expect(
      await screen.findByRole("heading", { name: "Откройте LLM Hub из меню приложения" }),
    ).toBeVisible();
    expect(screen.queryByRole("navigation", { name: "Разделы" })).not.toBeInTheDocument();
  });

  it("shows the window when the session is there", async () => {
    renderApp("/providers");

    expect(await screen.findByRole("navigation", { name: "Разделы" })).toBeVisible();
  });

  // Serve may come up from the menu bar or the CLI while any screen is open: the screen's
  // core_not_running gives way to its data without the user leaving it.
  it("loads the open screen once the gateway comes up", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let running = false;
      server.use(
        http.get("/app/info", () =>
          HttpResponse.json({ ...appInfo, gateway: { running, port: running ? 4000 : null } }),
        ),
        http.get("/api/skills", () =>
          running ? list(skills) : apiError(503, "core_not_running", "serve is not running"),
        ),
      );
      renderApp("/skills");
      expect(await screen.findByText("Шлюз llmhub не запущен.")).toBeVisible();

      running = true;
      await vi.advanceTimersByTimeAsync(3000);

      const loaded = await screen.findByRole("list", { name: "Навыки" });
      for (const skill of skills) expect(loaded).toHaveTextContent(skill.name);
      expect(screen.queryByText("Шлюз llmhub не запущен.")).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["/chat/new", "/providers", "/models", "/mcp", "/skills", "/log"])(
    "%s says how to install llmhub when the app did not find it",
    async (path) => {
      server.use(
        http.get("/app/info", () =>
          HttpResponse.json({
            ...appInfo,
            llmhub_found: false,
            gateway: { running: false, port: null },
          }),
        ),
        http.all("/api/*", () => apiError(503, "core_not_running", "serve is not running")),
      );

      renderApp(path);

      expect(
        await screen.findByRole("heading", { name: "Не найдена программа llmhub" }),
      ).toBeVisible();
      expect(screen.getByRole("navigation", { name: "Разделы" })).toBeVisible();
      expect(screen.queryByText("Шлюз llmhub не запущен.")).not.toBeInTheDocument();
    },
  );
});
