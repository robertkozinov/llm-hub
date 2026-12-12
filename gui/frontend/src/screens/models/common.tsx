// Pieces both integration screens (models, MCP) use.
import { useEffect, useState } from "react";
import { ApiError } from "../../api/client";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import styles from "./common.module.css";

export function useDebounced<T>(value: T, ms: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), ms);
    return () => clearTimeout(timer);
  }, [value, ms]);
  return debounced;
}

/**
 * The integrations service is down: nothing on these screens can work, so it takes the screen.
 * Only for errors of queries; a failed action is an error line next to it.
 */
export function isUnavailable(...errors: unknown[]): boolean {
  return errors.some((e) => e instanceof ApiError && e.code === "integrations_unavailable");
}

export function IntegrationsBanner({ onRetry }: { onRetry: () => void }) {
  return (
    <div className={styles.banner} role="alert">
      <Icon name="warning" size={28} className={styles.bannerIcon} />
      <p>{errorText({ code: "integrations_unavailable" })}</p>
      <Button onClick={onRetry}>Повторить</Button>
    </div>
  );
}

/** An error line above a list; the text comes from the dictionary by code. */
export function ErrorLine({ error }: { error: unknown }) {
  if (!error) return null;
  return (
    <p className={styles.error} role="alert">
      {errorText(error)}
    </p>
  );
}
