import { useRef } from "react";
import styles from "./Providers.module.css";

const SHOWN = 4;

/** «AIza••••»: the prefix tells which key it is (sk-, AIza), the rest stays hidden. */
export function maskKey(key: string): string {
  return key.slice(0, SHOWN) + "•".repeat(Math.max(0, key.length - SHOWN));
}

type Props = {
  value: string;
  onChange: (value: string) => void;
  label: string;
  invalid?: boolean;
};

/**
 * The key field of figure 10. It is a real password field, so password managers and the
 * system treat it as one; its own characters are transparent and a mask drawn over it in the
 * same monospace font shows the first four characters as text and bullets for the rest (the
 * input's value is, as in any field, readable by the page's scripts). Keys are longer than the
 * field (OpenAI's are ~160 characters), so the mask scrolls with it.
 */
export function SecretField({ value, onChange, label, invalid }: Props) {
  const mask = useRef<HTMLSpanElement>(null);
  const follow = (input: HTMLInputElement) => {
    if (mask.current) mask.current.scrollLeft = input.scrollLeft;
  };
  return (
    <div className={styles.secret}>
      <input
        type="password"
        aria-label={label}
        aria-invalid={invalid || undefined}
        value={value}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => {
          onChange(e.target.value);
          follow(e.target);
        }}
        onScroll={(e) => follow(e.currentTarget)}
        onSelect={(e) => follow(e.currentTarget)}
        onKeyUp={(e) => follow(e.currentTarget)}
      />
      <span ref={mask} className={styles.mask} aria-hidden data-testid="key-mask">
        {maskKey(value)}
      </span>
    </div>
  );
}
