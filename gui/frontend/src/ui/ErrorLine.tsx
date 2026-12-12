import { errorText } from "../i18n";
import styles from "./ErrorLine.module.css";

/** An error line above a list; the text comes from the dictionary by code. */
export function ErrorLine({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <p className={styles.error} role="alert">
      {errorText(error)}
    </p>
  );
}
