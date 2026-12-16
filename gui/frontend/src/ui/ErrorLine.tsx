import { errorText } from "../i18n";
import styles from "./ErrorLine.module.css";

type Props = {
  /** An error of the API (shown by its code), a ready text, or nothing. */
  error: unknown;
  /** Where the line sits; without it, the gap of a line above a list. */
  className?: string;
};

/** An error line: the one look of errors next to what failed. */
export function ErrorLine({ error, className }: Props) {
  if (!error) return null;
  return (
    <p className={`${styles.error} ${className ?? styles.aboveList}`} role="alert">
      {typeof error === "string" ? error : errorText(error)}
    </p>
  );
}
