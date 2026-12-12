import { useCallback, useState } from "react";
import { useAppInfo } from "../../api/app";
import type { Provider } from "../../api/types";
import { ScreenToolbar } from "../../app/Toolbar";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { useFollowGateway, useProviders } from "./api";
import { ContextMenu } from "./ContextMenu";
import { GatewayCard } from "./GatewayCard";
import { KeySheet } from "./KeySheet";
import { LLMHubMissing } from "./LLMHubMissing";
import { ProviderList } from "./ProviderList";
import { RemoveKeySheet } from "./RemoveKeySheet";
import styles from "./Providers.module.css";

const KEYCHAIN_NOTE = "Ключи хранятся в связке ключей macOS и не покидают этот компьютер.";

type Open =
  | { sheet: "key"; provider: Provider | null }
  | { sheet: "remove"; provider: Provider }
  | { sheet: "menu"; provider: Provider; x: number; y: number }
  | null;

/** Figure 9: the gateway, then cloud and local providers with the state of their keys. */
export default function ProvidersScreen() {
  const info = useAppInfo();
  const providers = useProviders();
  const [open, setOpen] = useState<Open>(null);
  const close = useCallback(() => setOpen(null), []);
  useFollowGateway(info.data?.gateway.running);

  if (info.data && !info.data.llmhub_found) {
    return (
      <>
        <ScreenToolbar title="Провайдеры" />
        <LLMHubMissing />
      </>
    );
  }

  const cloud = providers.data?.filter((p) => p.kind === "cloud") ?? [];
  const local = providers.data?.filter((p) => p.kind === "local") ?? [];
  return (
    <>
      <ScreenToolbar
        title="Провайдеры"
        actions={
          <Button
            variant="icon"
            icon="plus"
            aria-label="Добавить провайдера"
            onClick={() => setOpen({ sheet: "key", provider: null })}
          />
        }
      />
      <div className={styles.screen}>
        <GatewayCard info={info.data} />
        {providers.error && (
          <p className={styles.error} role="alert">
            {errorText(providers.error)}
          </p>
        )}
        {providers.data && (
          <div className={styles.lists}>
            {[
              { title: "Облачные", items: cloud },
              { title: "Локальные", items: local },
            ]
              .filter((group) => group.items.length > 0)
              .map((group, i, groups) => (
                <ProviderList
                  key={group.title}
                  title={group.title}
                  providers={group.items}
                  footer={i === groups.length - 1 ? KEYCHAIN_NOTE : undefined}
                  onAddKey={(provider) => setOpen({ sheet: "key", provider })}
                  onActions={(provider, x, y) => setOpen({ sheet: "menu", provider, x, y })}
                />
              ))}
          </div>
        )}
      </div>
      {open?.sheet === "key" && <KeySheet provider={open.provider} onClose={close} />}
      {open?.sheet === "remove" && <RemoveKeySheet provider={open.provider} onClose={close} />}
      {open?.sheet === "menu" && (
        <ContextMenu
          x={open.x}
          y={open.y}
          onClose={close}
          items={[
            {
              label: "Заменить ключ…",
              onSelect: () => setOpen({ sheet: "key", provider: open.provider }),
            },
            {
              label: "Удалить ключ…",
              onSelect: () => setOpen({ sheet: "remove", provider: open.provider }),
            },
          ]}
        />
      )}
    </>
  );
}
