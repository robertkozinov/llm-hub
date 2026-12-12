import type { Provider } from "../../api/types";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Sheet } from "../../ui/Sheet";
import { useRemoveKey } from "./api";
import styles from "./Providers.module.css";

/** A key may exist nowhere else, so removing it is confirmed. */
export function RemoveKeySheet({ provider, onClose }: { provider: Provider; onClose: () => void }) {
  const remove = useRemoveKey();
  return (
    <Sheet
      open
      title={`Удалить ключ ${provider.name}?`}
      description="Ключ будет удалён из связки ключей macOS, модели провайдера станут недоступны."
      onClose={onClose}
      actions={
        <>
          <Button onClick={onClose}>Отменить</Button>
          <Button
            variant="primary"
            disabled={remove.isPending}
            onClick={() => remove.mutate(provider.code, { onSuccess: onClose })}
          >
            Удалить
          </Button>
        </>
      }
    >
      {remove.isError && (
        <p className={styles.error} role="alert">
          {errorText(remove.error)}
        </p>
      )}
    </Sheet>
  );
}
