import type { ReactNode } from "react";
import styles from "./Badge.module.css";

export type Tone = "neutral" | "success" | "warning" | "error" | "accent" | "link";

type Props = {
  tone?: Tone;
  /** A status dot before the text (figure 9: ● set, ○ missing). */
  dot?: "filled" | "hollow";
  children?: ReactNode;
};

/** A coloured status mark: dot, text or both — «● Работает», «⚠ Недостаточно памяти». */
export function Badge({ tone = "neutral", dot, children }: Props) {
  return (
    <span className={[styles.badge, styles[tone]].join(" ")}>
      {dot && <span className={[styles.dot, styles[dot]].join(" ")} aria-hidden />}
      {children}
    </span>
  );
}
