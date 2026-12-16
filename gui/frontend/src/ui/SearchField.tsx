import type { InputHTMLAttributes } from "react";
import { Icon } from "./Icon";
import styles from "./SearchField.module.css";

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, "onChange" | "type"> & {
  value: string;
  onChange: (value: string) => void;
  /** Accessible name; the placeholder is not one. */
  label: string;
};

/** The search of the title bar (figures 11, 12). */
export function SearchField({ value, onChange, label, className, ...rest }: Props) {
  return (
    <label className={[styles.field, className].filter(Boolean).join(" ")}>
      <Icon name="search" size={13} />
      <input
        type="search"
        aria-label={label}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        spellCheck={false}
        {...rest}
      />
    </label>
  );
}
