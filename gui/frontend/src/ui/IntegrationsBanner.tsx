import { errorText } from "../i18n";
import { Button } from "./Button";
import { Icon } from "./Icon";
import styles from "./IntegrationsBanner.module.css";

/** The integrations service is down: takes the whole screen of models or MCP. */
export function IntegrationsBanner({ onRetry }: { onRetry: () => void }) {
  return (
    <div className={styles.banner} role="alert">
      <Icon name="warning" size={28} className={styles.icon} />
      <p>{errorText({ code: "integrations_unavailable" })}</p>
      <Button onClick={onRetry}>Повторить</Button>
    </div>
  );
}
