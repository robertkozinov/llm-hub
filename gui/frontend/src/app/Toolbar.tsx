// The title bar is the window's toolbar (figure 6): the shell draws it, each screen puts its
// title and controls into it.
import { useEffect, type ReactNode } from "react";
import { createSlot } from "./slot";
import styles from "./Shell.module.css";

const Title = createSlot("ToolbarTitle");
const Actions = createSlot("ToolbarActions");

export function ToolbarProvider({ children }: { children: ReactNode }) {
  return (
    <Title.Provider>
      <Actions.Provider>{children}</Actions.Provider>
    </Title.Provider>
  );
}

/** The screen's part of the title bar: its title, then its controls at the right edge. */
export function ToolbarSlot() {
  return (
    <>
      <Title.Target as="h1" className={styles.title} />
      <Actions.Target className={styles.actions} />
    </>
  );
}

type Props = {
  title: string;
  /** Controls at the right of the title bar: model picker, segmented switch, search, +. */
  actions?: ReactNode;
};

export function ScreenToolbar({ title, actions }: Props) {
  useEffect(() => {
    document.title = title ? `${title} — LLM Hub` : "LLM Hub";
  }, [title]);
  return (
    <>
      <Title.Fill>{title}</Title.Fill>
      {actions && <Actions.Fill>{actions}</Actions.Fill>}
    </>
  );
}
