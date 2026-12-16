import { createContext, useContext, useEffect, useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import styles from "./Sheet.module.css";

type Props = {
  open: boolean;
  title: string;
  description?: ReactNode;
  onClose: () => void;
  children: ReactNode;
  /** Buttons at the bottom right, the main one last (figure 10). */
  actions?: ReactNode;
};

/**
 * Where sheets are mounted. The shell provides its window: a sheet then dims and centres on the
 * content area right of the sidebar (figure 10), which the window marks with --sheet-area-left.
 */
export const SheetHost = createContext<HTMLElement | null>(null);

const FOCUSABLE = "input, textarea, select, button, [tabindex]:not([tabindex='-1'])";

/** A macOS sheet: hangs from the title bar over the content area, which is dimmed (figure 10). */
export function Sheet({ open, title, description, onClose, children, actions }: Props) {
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  const host = useContext(SheetHost);

  useEffect(() => {
    if (!open) return;
    const first = panel.current?.querySelector<HTMLElement>(FOCUSABLE);
    (first ?? panel.current)?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;
  return createPortal(
    <>
      <div className={styles.backdrop} data-testid="sheet-backdrop" onClick={onClose} />
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={styles.sheet}
      >
        <h2 id={titleId} className={styles.title}>
          {title}
        </h2>
        {description && <p className={styles.description}>{description}</p>}
        <div className={styles.body}>{children}</div>
        {actions && <div className={styles.actions}>{actions}</div>}
      </div>
    </>,
    host ?? document.body,
  );
}
