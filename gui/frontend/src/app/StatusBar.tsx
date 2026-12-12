// The status line under the chat input (figure 6): provider, context % and skill on the left,
// the shortcut hint on the right. The shell keeps the place, the chat screen fills it.
import type { ReactNode } from "react";
import { createSlot } from "./slot";
import styles from "./Shell.module.css";

const Status = createSlot("StatusBar");

export const StatusBarProvider = Status.Provider;

export function StatusBarSlot() {
  return <Status.Target className={styles.statusbar} />;
}

export function ScreenStatusBar({ children }: { children: ReactNode }) {
  return <Status.Fill>{children}</Status.Fill>;
}
