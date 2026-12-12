import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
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
