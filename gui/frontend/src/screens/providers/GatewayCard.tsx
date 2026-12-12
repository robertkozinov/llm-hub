import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useGatewaySwitch, type AppInfo } from "../../api/app";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { Toggle } from "../../ui/Toggle";
import { providersKey } from "./api";
import { copyText, gatewayAddress } from "./text";
import styles from "./Providers.module.css";

const COPIED_FOR_MS = 1500;

/**
 * The first row of figure 9: llmhub serve as the gateway for other programs. The switch starts
 * and stops serve from the app; a browser tab only shows the status (the app's Go side refuses
 * the switch there).
 */
export function GatewayCard({ info }: { info: AppInfo | undefined }) {
  const queryClient = useQueryClient();
  const gatewaySwitch = useGatewaySwitch();
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), COPIED_FOR_MS);
    return () => clearTimeout(timer);
  }, [copied]);

  const port = info?.gateway.port ?? null;
  const running = info?.gateway.running ?? false;
  const pending = gatewaySwitch.isPending;
  const on = pending ? (gatewaySwitch.variables ?? running) : running;

  let status = "Остановлен";
  if (pending) status = on ? "Запускается…" : "Останавливается…";
  else if (running && port !== null)
    status = `Работает · 127.0.0.1:${port} · OpenAI-совместимый API`;

  const toggle = (next: boolean) =>
    gatewaySwitch.mutate(next, {
      // Lists of the core answer core_not_running while serve is down.
      onSettled: () => queryClient.invalidateQueries({ queryKey: providersKey }),
    });

  return (
    <section className={styles.gateway} aria-label="Шлюз">
      <div className={styles.gatewayRow}>
        <span className={running && !pending ? styles.gatewayOn : styles.gatewayOff}>
          <Icon name={running ? "check-circle" : pending ? "clock" : "warning"} size={24} />
        </span>
        <div className={styles.gatewayText}>
          <h2 className={styles.gatewayTitle}>Шлюз</h2>
          <p className={styles.gatewayStatus}>{status}</p>
        </div>
        <Button
          disabled={!running || port === null}
          onClick={() => {
            if (port === null) return;
            void copyText(gatewayAddress(port)).then(() => setCopied(true));
          }}
        >
          {copied ? "Скопировано" : "Скопировать адрес"}
        </Button>
        {info?.mode === "desktop" && (
          <Toggle label="Шлюз" checked={on} disabled={pending} onChange={toggle} />
        )}
      </div>
      {gatewaySwitch.error && !pending && (
        <p className={styles.error} role="alert">
          {errorText(gatewaySwitch.error)}
        </p>
      )}
    </section>
  );
}
