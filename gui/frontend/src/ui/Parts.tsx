import { Fragment, type ReactNode } from "react";
import styles from "./Parts.module.css";

export type Tone = "muted" | "text" | "link" | "accent" | "success" | "warning" | "error" | "skill";
export type Part = readonly [ReactNode, Tone] | false | null | undefined | 0 | "";

/**
 * Short labels in one line ("Q4_K_M 4,7 ГБ"), told apart by colour instead of a separator
 * character: the middle dot is not used in this UI, and a comma clashes with decimal commas.
 * Renders no wrapper, so the labels stay inline text of whatever holds them.
 */
export function Parts({ items }: { items: readonly Part[] }) {
  const shown = items.filter((p): p is readonly [ReactNode, Tone] => Boolean(p));
  return (
    <>
      {shown.map(([text, tone], i) => (
        <Fragment key={i}>
          {i > 0 && " "}
          <span className={styles[tone]}>{text}</span>
        </Fragment>
      ))}
    </>
  );
}
