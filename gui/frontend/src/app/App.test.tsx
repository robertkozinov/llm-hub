import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { server } from "../mocks/server";
import { apiError } from "../mocks/handlers/respond";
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
});
