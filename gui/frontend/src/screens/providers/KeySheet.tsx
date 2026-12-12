import { useEffect, useId, useState, type FormEvent } from "react";
import type { AddProviderKey, AddProviderKeyResult, Provider } from "../../api/types";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { Sheet } from "../../ui/Sheet";
import { useSaveKey } from "./api";
import { SecretField } from "./SecretField";
import { modelsCount } from "./text";
import styles from "./Providers.module.css";

/** Long enough to read «Ключ действителен», short enough not to wait for it. */
const CLOSE_AFTER_MS = 1500;

type Result = { saved?: AddProviderKeyResult; error?: unknown } | null;

type Props = {
  /** The provider whose key is added or replaced; null — a new provider of one's own. */
  provider: Provider | null;
  onClose: () => void;
};

/**
 * The sheet of figure 10. The core checks the key with the provider before it saves it, so
 * «Добавить» is also the check: the answer says how many models the key opens, or why the
 * provider refused it.
 */
export function KeySheet({ provider, onClose }: Props) {
  const formId = useId();
  const save = useSaveKey();
  const [code, setCode] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [key, setKey] = useState("");
  // The answer is kept here and the mutation reset at once: its variables hold the key.
  const [result, setResult] = useState<Result>(null);

  useEffect(() => {
    if (result?.saved === undefined) return;
    const timer = setTimeout(onClose, CLOSE_AFTER_MS);
    return () => clearTimeout(timer);
  }, [result, onClose]);

  const custom = provider === null;
  const replacing = provider !== null && provider.key !== "missing";
  const title = custom
    ? "Добавить провайдера"
    : `${replacing ? "Заменить" : "Добавить"} ключ ${provider.name}`;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    // Saved already: the button stays as on figure 10 and closes the sheet sooner.
    if (result?.saved !== undefined) {
      onClose();
      return;
    }
    const body: AddProviderKey = custom
      ? { code: code.trim(), base_url: baseUrl.trim(), api_key: key }
      : { code: provider.code, api_key: key };
    setResult(null);
    save.mutate(body, {
      onSuccess: (saved) => setResult({ saved }),
      onError: (error) => setResult({ error }),
      onSettled: () => save.reset(),
    });
  };

  const ready = key !== "" && (!custom || (code.trim() !== "" && baseUrl.trim() !== ""));
  return (
    <Sheet
      open
      title={title}
      description="Ключ будет сохранён в связке ключей macOS."
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>Отменить</Button>
          <Button variant="primary" type="submit" form={formId} disabled={!ready || save.isPending}>
            {replacing ? "Заменить" : "Добавить"}
          </Button>
        </>
      }
    >
      <form id={formId} className={styles.form} onSubmit={submit}>
        {custom && (
          <>
            <input
              className={styles.input}
              aria-label="Код"
              placeholder="Код, например openrouter"
              value={code}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => setCode(e.target.value)}
            />
            <input
              className={styles.input}
              aria-label="Адрес API"
              placeholder="https://…/v1"
              value={baseUrl}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => setBaseUrl(e.target.value)}
            />
          </>
        )}
        <SecretField
          label="Ключ API"
          value={key}
          onChange={setKey}
          invalid={result?.error !== undefined}
        />
        <KeyCheck pending={save.isPending} result={result} />
      </form>
    </Sheet>
  );
}

function KeyCheck({ pending, result }: { pending: boolean; result: Result }) {
  if (pending) return <p className={styles.checking}>Проверяем ключ…</p>;
  if (result?.saved) {
    return (
      <p className={styles.valid} role="status">
        <Icon name="check" size={13} />
        Ключ действителен · доступно {modelsCount(result.saved.models)}
      </p>
    );
  }
  if (result?.error !== undefined) {
    return (
      <p className={styles.error} role="alert">
        {errorText(result.error)}
      </p>
    );
  }
  return null;
}
