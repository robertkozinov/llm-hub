import type { ReactNode } from "react";
import styles from "./List.module.css";

type Props = {
  /** The caption above the group in capitals: ОБЛАЧНЫЕ, РЕКОМЕНДОВАННЫЕ. */
  title?: string;
  /** The muted note under the group. */
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
};

/** A grouped list: rows in one rounded box, separated by hairlines (figures 9, 11–13). */
export function List({ title, footer, children, className }: Props) {
  return (
    <section className={[styles.section, className].filter(Boolean).join(" ")}>
      {title && <h2 className={styles.title}>{title}</h2>}
      <ul className={styles.list} aria-label={title}>
        {children}
      </ul>
      {footer && <p className={styles.footer}>{footer}</p>}
    </section>
  );
}
