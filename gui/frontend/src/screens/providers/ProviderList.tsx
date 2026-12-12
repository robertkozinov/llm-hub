import type { MouseEvent, ReactNode } from "react";
import type { Provider } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { List } from "../../ui/List";
import { Parts } from "../../ui/Parts";
import { Row } from "../../ui/Row";
import { hostOf, modelsCount } from "./text";
import styles from "./Providers.module.css";

type Props = {
  title: string;
  providers: Provider[];
  footer?: ReactNode;
  onAddKey: (p: Provider) => void;
  /** Opens the key actions at the pointer; providers without a key of their own have none. */
  onActions: (p: Provider, x: number, y: number) => void;
};

/** Providers with a key that can be replaced or removed: cloud ones that have it. */
export function hasKeyActions(p: Provider): boolean {
  return p.key === "set" || p.key === "unavailable";
}

/** A group of figure 9: ● with a key or local, ○ without a key, ⚠ the Keychain did not give it. */
export function ProviderList({ title, providers, footer, onAddKey, onActions }: Props) {
  // Row passes no event to its handlers, so clicks are caught here (the menu opens at the
  // pointer) and the provider is found by the mark on its row.
  const openActions = (e: MouseEvent) => {
    if ((e.target as Element).closest("button")) return;
    const code = (e.target as Element).closest("li")?.querySelector<HTMLElement>("[data-provider]")
      ?.dataset.provider;
    const provider = providers.find((p) => p.code === code);
    if (!provider || !hasKeyActions(provider)) return;
    e.preventDefault();
    onActions(provider, e.clientX, e.clientY);
  };

  return (
    <div onClick={openActions} onContextMenu={openActions}>
      <List title={title} footer={footer}>
        {providers.map((p) => (
          <Row
            key={p.code}
            mono
            leading={<StateDot provider={p} />}
            title={
              <span className={p.key === "missing" ? styles.absent : undefined}>{p.name}</span>
            }
            trailing={<Trailing provider={p} onAddKey={onAddKey} />}
            chevron={p.key !== "missing"}
            // Only for the hover look of a clickable row: openActions above does the work.
            onClick={hasKeyActions(p) ? () => {} : undefined}
          />
        ))}
      </List>
    </div>
  );
}

function StateDot({ provider }: { provider: Provider }) {
  return (
    <span data-provider={provider.code} className={styles.dot}>
      {provider.key === "missing" ? (
        <Badge tone="neutral" dot="hollow" />
      ) : provider.key === "unavailable" ? (
        <Badge tone="warning" dot="filled" />
      ) : (
        <Badge tone="success" dot="filled" />
      )}
    </span>
  );
}

function Trailing({ provider, onAddKey }: { provider: Provider; onAddKey: (p: Provider) => void }) {
  switch (provider.key) {
    case "missing":
      return <Button onClick={() => onAddKey(provider)}>Добавить ключ…</Button>;
    case "not_needed":
      return (
        <span className={styles.meta}>
          <span>
            <Parts
              items={[
                [hostOf(provider.base_url), "text"],
                [modelsCount(provider.models), "muted"],
              ]}
            />
          </span>
        </span>
      );
    case "unavailable":
      return (
        <span className={styles.meta}>
          <Badge tone="warning">Ключ недоступен</Badge>
          <span>{modelsCount(provider.models)}</span>
        </span>
      );
    default:
      return <span className={styles.meta}>{modelsCount(provider.models)}</span>;
  }
}
