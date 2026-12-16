import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { conversations } from "../mocks/data/chat";
import { renderApp } from "../test/render";

const MENU = ["Новый чат", "Провайдеры", "Модели", "MCP", "Навыки", "Журнал"];

describe("Shell", () => {
  it("shows the menu of figure 6 with its sections", async () => {
    renderApp("/chat/new");

    const nav = await screen.findByRole("navigation", { name: "Разделы" });
    for (const item of MENU) expect(within(nav).getByRole("link", { name: item })).toBeVisible();
    for (const section of ["Недавние", "Ресурсы", "Обзор"]) {
      expect(within(nav).getByText(section)).toBeVisible();
    }
  });

  it("lists recent chats from the core under Недавние", async () => {
    renderApp("/chat/new");

    const recent = await screen.findByRole("list", { name: "Недавние" });
    const titles = await within(recent).findAllByRole("link");
    expect(titles.map((a) => a.textContent)).toEqual(conversations.map((c) => c.title));
  });

  it.each([
    { item: "Провайдеры", title: "Провайдеры", path: "/providers" },
    { item: "Модели", title: "Модели", path: "/models" },
    { item: "MCP", title: "MCP-серверы", path: "/mcp" },
    { item: "Навыки", title: "Навыки", path: "/skills" },
    { item: "Журнал", title: "Журнал", path: "/log" },
  ])("$item opens its screen and marks the menu item", async ({ item, title, path }) => {
    const { router } = renderApp("/chat/new");
    const nav = await screen.findByRole("navigation", { name: "Разделы" });

    await userEvent.click(within(nav).getByRole("link", { name: item }));

    expect(await screen.findByRole("heading", { level: 1, name: title })).toBeVisible();
    expect(router.state.location.pathname).toBe(path);
    expect(within(nav).getByRole("link", { name: item })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Новый чат" })).not.toHaveAttribute(
      "aria-current",
    );
  });

  it("opens a recent chat and marks it", async () => {
    const { router } = renderApp("/providers");
    const recent = await screen.findByRole("list", { name: "Недавние" });

    await userEvent.click(await within(recent).findByRole("link", { name: "REST и gRPC" }));

    expect(router.state.location.pathname).toBe("/chat/1");
    expect(within(recent).getByRole("link", { name: "REST и gRPC" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("the sidebar button hides and shows the menu", async () => {
    renderApp("/chat/new");
    await screen.findByRole("navigation", { name: "Разделы" });

    await userEvent.click(screen.getByRole("button", { name: "Скрыть боковое меню" }));
    expect(screen.queryByRole("navigation", { name: "Разделы" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Показать боковое меню" }));
    expect(screen.getByRole("navigation", { name: "Разделы" })).toBeVisible();
  });

  it("goes to a new chat from the root", async () => {
    const { router } = renderApp("/");
    const nav = await screen.findByRole("navigation", { name: "Разделы" });

    expect(router.state.location.pathname).toBe("/chat/new");
    expect(within(nav).getByRole("link", { name: "Новый чат" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });
});
