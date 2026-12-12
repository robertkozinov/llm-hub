import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http } from "msw";
import { describe, expect, it } from "vitest";
import { skills } from "../../mocks/data/skills";
import { apiError } from "../../mocks/handlers/respond";
import { server } from "../../mocks/server";
import { renderApp } from "../../test/render";

// The debounce is 600 ms of real time: waits get room above it.
const SAVED = { timeout: 3000 };

/**
 * Requests that reach the mock core. The spy answers nothing, so the core's own handler still
 * replies.
 */
function spy(method: "post" | "patch" | "delete", path: string) {
  const calls: { params: Record<string, unknown>; body: unknown }[] = [];
  server.use(
    http[method](path, async ({ request, params }) => {
      const body = method === "delete" ? undefined : await request.clone().json();
      calls.push({ params: { ...params }, body });
    }),
  );
  return calls;
}

function skillList() {
  return screen.getByRole("list", { name: "Навыки" });
}

// The core lists skills by name (byte order): Latin before Cyrillic.
const byName = [...skills].sort((a, b) => (a.name < b.name ? -1 : 1));
const first = byName[0] as (typeof skills)[number];
const second = byName[1] as (typeof skills)[number];
const third = byName[2] as (typeof skills)[number];

describe("Skills", () => {
  it("lists skills by name and opens the first one in the editor", async () => {
    renderApp("/skills");

    expect(await screen.findByRole("textbox", { name: "Имя навыка" })).toHaveValue(first.name);
    const names = within(skillList())
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(names).toEqual(byName.map((s) => `/${s.name}`));
    expect(screen.getByRole("textbox", { name: "Инструкции" })).toHaveValue(first.prompt);
    expect(screen.getByRole("textbox", { name: "Описание" })).toHaveValue(first.description);
  });

  it.each([
    { field: "Имя навыка", typed: "-2", body: { name: `${first.name}-2` } },
    { field: "Описание", typed: "!", body: { description: `${first.description}!` } },
    { field: "Инструкции", typed: " Кратко.", body: { prompt: `${first.prompt} Кратко.` } },
  ])("skill autosaves after typing into $field", async ({ field, typed, body }) => {
    const patches = spy("patch", "/api/skills/:id");
    renderApp("/skills");

    await userEvent.type(await screen.findByRole("textbox", { name: field }), typed);

    expect(patches, "saves only after a pause in typing").toEqual([]);
    await waitFor(() => expect(patches).toHaveLength(1), SAVED);
    expect(patches[0]).toEqual({ params: { id: String(first.id) }, body });
  });

  it("saves pending edits when another skill is opened", async () => {
    const patches = spy("patch", "/api/skills/:id");
    renderApp("/skills");

    await userEvent.type(await screen.findByRole("textbox", { name: "Описание" }), "!");
    await userEvent.click(within(skillList()).getByRole("button", { name: `/${second.name}` }));

    await waitFor(() => expect(patches).toHaveLength(1));
    expect(patches[0]).toEqual({
      params: { id: String(first.id) },
      body: { description: `${first.description}!` },
    });
    expect(screen.getByRole("textbox", { name: "Имя навыка" })).toHaveValue(second.name);
  });

  it("duplicate skill name shows field error", async () => {
    renderApp("/skills");
    const name = await screen.findByRole("textbox", { name: "Имя навыка" });

    await userEvent.clear(name);
    await userEvent.type(name, third.name);

    expect(await screen.findByText("Навык с таким именем уже есть.", {}, SAVED)).toBeVisible();
    expect(name).toHaveAttribute("aria-invalid", "true");
    expect(name).toHaveAccessibleDescription("Навык с таким именем уже есть.");
    expect(
      within(skillList()).getByRole("button", { name: `/${first.name}` }),
      "the list keeps the saved name",
    ).toBeVisible();
  });

  it("does not drop edits of a skill that failed to save when another is opened", async () => {
    renderApp("/skills");
    const name = await screen.findByRole("textbox", { name: "Имя навыка" });
    await userEvent.clear(name);
    await userEvent.type(name, third.name);
    await screen.findByText("Навык с таким именем уже есть.", {}, SAVED);
    await userEvent.type(screen.getByRole("textbox", { name: "Инструкции" }), " Ещё.");

    await userEvent.click(within(skillList()).getByRole("button", { name: `/${second.name}` }));

    const dialog = screen.getByRole("dialog", { name: "Изменения не сохранены" });
    expect(dialog).toHaveTextContent("Навык с таким именем уже есть.");
    await userEvent.click(within(dialog).getByRole("button", { name: "Остаться" }));
    expect(screen.getByRole("textbox", { name: "Имя навыка" })).toHaveValue(third.name);
    expect(screen.getByRole("textbox", { name: "Инструкции" })).toHaveValue(`${first.prompt} Ещё.`);
  });

  it("shows an error of the save made on leaving a skill", async () => {
    server.use(
      http.patch("/api/skills/:id", () => apiError(500, "internal_error", "database is locked")),
    );
    renderApp("/skills");

    await userEvent.type(await screen.findByRole("textbox", { name: "Описание" }), "!");
    await userEvent.click(within(skillList()).getByRole("button", { name: `/${second.name}` }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(`/${first.name}`);
    expect(alert).toHaveTextContent("Внутренняя ошибка");
  });

  it("delete skill", async () => {
    const deletes = spy("delete", "/api/skills/:id");
    renderApp("/skills");

    await userEvent.click(await screen.findByRole("button", { name: "Удалить навык" }));
    const dialog = screen.getByRole("dialog", { name: `Удалить навык /${first.name}?` });
    await userEvent.click(within(dialog).getByRole("button", { name: "Удалить" }));

    await waitFor(() =>
      expect(within(skillList()).queryByRole("button", { name: `/${first.name}` })).toBeNull(),
    );
    expect(deletes).toEqual([{ params: { id: String(first.id) }, body: undefined }]);
    expect(screen.getByRole("textbox", { name: "Имя навыка" })).toHaveValue(second.name);
  });

  it("creates a new skill once it has a name and instructions", async () => {
    const posts = spy("post", "/api/skills");
    renderApp("/skills");

    await userEvent.click(await screen.findByRole("button", { name: "Новый навык" }));
    const name = screen.getByRole("textbox", { name: "Имя навыка" });
    expect(name).toHaveValue("");
    expect(name).toHaveFocus();
    await userEvent.type(name, "summary");
    await userEvent.type(screen.getByRole("textbox", { name: "Инструкции" }), "Summarize.");

    await waitFor(() => expect(posts).toHaveLength(1), SAVED);
    expect(posts[0]?.body).toEqual({ name: "summary", description: "", prompt: "Summarize." });
    expect(within(skillList()).getByRole("button", { name: "/summary" })).toHaveAttribute(
      "aria-current",
      "true",
    );
  });

  it("keeps typing done while a new skill is being created and saves it with PATCH", async () => {
    // A slow core: the user keeps typing while the skill is created. Handlers added later run
    // first, so the spies see the request before the delay.
    server.use(
      http.post("/api/skills", async () => {
        await delay(400);
      }),
    );
    const posts = spy("post", "/api/skills");
    const patches = spy("patch", "/api/skills/:id");
    renderApp("/skills");

    await userEvent.click(await screen.findByRole("button", { name: "Новый навык" }));
    await userEvent.type(screen.getByRole("textbox", { name: "Имя навыка" }), "summary");
    const prompt = screen.getByRole("textbox", { name: "Инструкции" });
    await userEvent.type(prompt, "Summarize.");
    await waitFor(() => expect(posts).toHaveLength(1), SAVED);
    await userEvent.type(prompt, " Briefly.");

    await waitFor(() => expect(patches).toHaveLength(1), SAVED);
    expect(patches[0]).toEqual({
      params: { id: "100" },
      body: { prompt: "Summarize. Briefly." },
    });
    expect(prompt).toHaveValue("Summarize. Briefly.");
    expect(posts).toHaveLength(1);
  });
});
