import { useEffect, useRef, type KeyboardEvent } from "react";
import type { Model } from "../../api/types";
import { Icon } from "../../ui/Icon";
import { useClickOutside } from "../../ui/useClickOutside";
import { modelLabel } from "./queries";
import styles from "./Chat.module.css";

type Props = {
  models: Model[];
  value: string;
  onChange: (id: string) => void;
  open: boolean;
  /** Escape is handled by the chat: it closes this list before it stops a turn. */
  onOpenChange: (open: boolean) => void;
};

/** The model button of the title bar (figures 5–8) and its list. */
export function ModelPicker({ models, value, onChange, open, onOpenChange }: Props) {
  const root = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const current = models.find((m) => m.id === value);
  useClickOutside(root, open, () => onOpenChange(false));

  useEffect(() => {
    if (!open) return;
    const options = list.current?.querySelectorAll<HTMLElement>("[role=option]");
    const selected = list.current?.querySelector<HTMLElement>("[aria-selected=true]");
    (selected ?? options?.[0])?.focus();
  }, [open]);

  const choose = (id: string) => {
    onChange(id);
    onOpenChange(false);
    button.current?.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLUListElement>) => {
    const options = [...(list.current?.querySelectorAll<HTMLElement>("[role=option]") ?? [])];
    const at = options.indexOf(document.activeElement as HTMLElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const step = e.key === "ArrowDown" ? 1 : -1;
      options[(at + step + options.length) % options.length]?.focus();
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      const id = options[at]?.dataset.id;
      if (id) choose(id);
    }
  };

  return (
    <div ref={root} className={styles.picker}>
      <button
        ref={button}
        type="button"
        className={styles.modelButton}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-keyshortcuts="Meta+K"
        onClick={() => onOpenChange(!open)}
      >
        <span className={styles.dot} aria-hidden />
        {value ? modelLabel(current, value) : "Модель"}
        <Icon name="chevrons-up-down" size={11} className={styles.muted} />
      </button>
      {open && (
        <ul
          ref={list}
          role="listbox"
          aria-label="Модели"
          className={`${styles.menu} ${styles.modelMenu}`}
          onKeyDown={onKeyDown}
        >
          {models.map((m) => (
            <li
              key={m.id}
              role="option"
              tabIndex={-1}
              data-id={m.id}
              aria-selected={m.id === value}
              className={styles.menuItem}
              onClick={() => choose(m.id)}
            >
              <span className={styles.strong}>{modelLabel(m, m.id)}</span>
              <span className={styles.muted}> {m.provider}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
