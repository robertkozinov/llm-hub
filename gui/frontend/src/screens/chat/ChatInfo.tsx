import { useRef } from "react";
import type { Conversation, Model } from "../../api/types";
import { Icon } from "../../ui/Icon";
import { useClickOutside } from "../../ui/useClickOutside";
import styles from "./Chat.module.css";

const date = new Intl.DateTimeFormat("ru", { dateStyle: "medium", timeStyle: "short" });

/** The ⓘ of figures 6–8: what the chat runs on. */
type Props = {
  chat: Conversation;
  model: Model | undefined;
  open: boolean;
  onOpenChange: (open: boolean) => void;
};

export function ChatInfo({ chat, model, open, onOpenChange }: Props) {
  const root = useRef<HTMLDivElement>(null);
  useClickOutside(root, open, () => onOpenChange(false));
  return (
    <div ref={root} className={styles.picker}>
      <button
        type="button"
        className={styles.infoButton}
        aria-label="О чате"
        aria-expanded={open}
        onClick={() => onOpenChange(!open)}
      >
        <Icon name="info" size={15} />
      </button>
      {open && (
        <dl className={`${styles.menu} ${styles.modelMenu} ${styles.info}`}>
          <dt>Модель</dt>
          <dd>{chat.model}</dd>
          {model?.context_length && (
            <>
              <dt>Контекст</dt>
              <dd>{model.context_length.toLocaleString("ru")} токенов</dd>
            </>
          )}
          <dt>Создан</dt>
          <dd>
            {date.format(new Date(chat.created_at))}
            {chat.source === "cli" && ", из llmhub chat"}
          </dd>
        </dl>
      )}
    </div>
  );
}
