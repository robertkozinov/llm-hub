import type { ReactNode } from "react";
import { Icon } from "./Icon";
import styles from "./Row.module.css";

type Props = {
  /** Icon or status dot on the left. */
  leading?: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  /** Buttons, switches, values on the right. */
  trailing?: ReactNode;
  /** Title and subtitle in the monospace font of the content (most rows of the mockups). */
  mono?: boolean;
  /** Shows the › of a row that opens details. */
  chevron?: boolean;
  onClick?: () => void;
  selected?: boolean;
};

/** A row of a List. */
export function Row({
  leading,
  title,
  subtitle,
  trailing,
  mono,
  chevron,
  onClick,
  selected,
}: Props) {
  const className = [styles.row, mono && styles.mono, onClick && styles.clickable]
    .filter(Boolean)
    .join(" ");
  return (
    <li className={className} aria-selected={selected} onClick={onClick}>
      {leading && <span className={styles.leading}>{leading}</span>}
      <span className={styles.text}>
        <span className={styles.title}>{title}</span>
        {subtitle && <span className={styles.subtitle}>{subtitle}</span>}
      </span>
      {trailing && <span className={styles.trailing}>{trailing}</span>}
      {chevron && <Icon name="chevron-right" size={10} className={styles.chevron} />}
    </li>
  );
}
