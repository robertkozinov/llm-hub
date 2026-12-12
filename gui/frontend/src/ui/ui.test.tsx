import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { ContextMenu } from "./ContextMenu";
import { ErrorLine } from "./ErrorLine";
import { ProgressRing } from "./ProgressRing";
import { Segmented } from "./Segmented";
import { Sheet } from "./Sheet";
import { Toggle } from "./Toggle";

describe("Toggle", () => {
  it.each([
    { checked: false, want: true },
    { checked: true, want: false },
  ])("is a switch that asks to become $want", async ({ checked, want }) => {
    const onChange = vi.fn();
    render(<Toggle label="Шлюз" checked={checked} onChange={onChange} />);

    const sw = screen.getByRole("switch", { name: "Шлюз" });
    expect(sw).toHaveAttribute("aria-checked", String(checked));
    await userEvent.click(sw);

    expect(onChange).toHaveBeenCalledWith(want);
  });

  it("does nothing when disabled", async () => {
    const onChange = vi.fn();
    render(<Toggle label="Шлюз" checked={false} onChange={onChange} disabled />);

    await userEvent.click(screen.getByRole("switch", { name: "Шлюз" }));

    expect(onChange).not.toHaveBeenCalled();
  });
});

describe("Segmented", () => {
  function Tabs() {
    const [value, setValue] = useState("catalog");
    return (
      <>
        <Segmented
          label="Вид"
          value={value}
          onChange={setValue}
          options={[
            { value: "catalog", label: "Каталог" },
            { value: "installed", label: "Установленные" },
          ]}
        />
        <p>выбрано: {value}</p>
      </>
    );
  }

  it("selects the clicked option", async () => {
    render(<Tabs />);
    expect(screen.getByRole("radio", { name: "Каталог" })).toBeChecked();

    await userEvent.click(screen.getByRole("radio", { name: "Установленные" }));

    expect(screen.getByRole("radio", { name: "Установленные" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Каталог" })).not.toBeChecked();
    expect(screen.getByText("выбрано: installed")).toBeVisible();
  });
});

describe("Sheet", () => {
  it.each([
    { how: "Escape", act: () => userEvent.keyboard("{Escape}") },
    { how: "the backdrop", act: () => userEvent.click(screen.getByTestId("sheet-backdrop")) },
  ])("closes on $how", async ({ act }) => {
    const onClose = vi.fn();
    render(
      <Sheet open title="Добавить ключ Google Gemini" onClose={onClose}>
        <input aria-label="Ключ" />
      </Sheet>,
    );
    expect(screen.getByRole("dialog", { name: "Добавить ключ Google Gemini" })).toBeVisible();

    await act();

    expect(onClose).toHaveBeenCalledOnce();
  });

  it("renders nothing when closed", () => {
    render(
      <Sheet open={false} title="Лист" onClose={() => {}}>
        текст
      </Sheet>,
    );

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("moves focus into the sheet", () => {
    render(
      <Sheet open title="Лист" onClose={() => {}}>
        <input aria-label="Ключ" />
      </Sheet>,
    );

    expect(screen.getByLabelText("Ключ")).toHaveFocus();
  });
});

describe("ProgressRing", () => {
  it("shows progress and stops on click", async () => {
    const onStop = vi.fn();
    render(<ProgressRing progress={0.42} onStop={onStop} label="Остановить загрузку" />);

    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "42");
    await userEvent.click(screen.getByRole("button", { name: "Остановить загрузку" }));

    expect(onStop).toHaveBeenCalledOnce();
  });

  it("is indeterminate without progress", () => {
    render(<ProgressRing progress={null} />);

    expect(screen.getByRole("progressbar")).not.toHaveAttribute("aria-valuenow");
  });
});

describe("ContextMenu", () => {
  function menu(x = 10, y = 10) {
    const onClose = vi.fn();
    const onEdit = vi.fn();
    render(
      <>
        <p>снаружи</p>
        <ContextMenu
          x={x}
          y={y}
          onClose={onClose}
          items={[
            { label: "Изменить", onSelect: onEdit },
            { label: "Удалить", onSelect: () => {} },
          ]}
        />
      </>,
    );
    return { onClose, onEdit };
  }

  it("focuses the first item, so the keyboard can choose at once", () => {
    menu();

    expect(screen.getByRole("menuitem", { name: "Изменить" })).toHaveFocus();
  });

  it("runs the chosen item and closes", async () => {
    const { onClose, onEdit } = menu();

    await userEvent.click(screen.getByRole("menuitem", { name: "Изменить" }));

    expect(onEdit).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
  });

  it.each([
    { how: "Escape", act: () => userEvent.keyboard("{Escape}") },
    { how: "a click elsewhere", act: () => userEvent.click(screen.getByText("снаружи")) },
    { how: "scrolling", act: async () => fireEvent.scroll(document) },
  ])("closes on $how", async ({ act }) => {
    const { onClose } = menu();

    await act();

    expect(onClose).toHaveBeenCalled();
  });

  it("stays inside the window when opened at its edge", () => {
    // jsdom lays nothing out: the menu's size is what a browser would measure.
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(
      new DOMRect(0, 0, 180, 60),
    );
    try {
      menu(window.innerWidth - 20, window.innerHeight - 10);

      const box = screen.getByRole("menu");
      expect(parseFloat(box.style.left) + 180).toBeLessThanOrEqual(window.innerWidth);
      expect(parseFloat(box.style.top) + 60).toBeLessThanOrEqual(window.innerHeight);
    } finally {
      vi.restoreAllMocks();
    }
  });
});

describe("ErrorLine", () => {
  it("shows the dictionary text of the error's code", () => {
    render(<ErrorLine error={{ code: "core_not_running", message: "serve is down" }} />);

    expect(screen.getByRole("alert")).toHaveTextContent("Шлюз llmhub не запущен.");
  });

  it("shows nothing without an error", () => {
    render(<ErrorLine error={null} />);

    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
