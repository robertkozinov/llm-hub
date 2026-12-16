import type { ButtonHTMLAttributes } from "react";
import { Icon, type IconName } from "./Icon";
import styles from "./Button.module.css";

type Variant = "default" | "primary" | "quiet" | "icon";

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  /** Leading icon; an "icon" button has nothing else and needs aria-label. */
  icon?: IconName;
};

/**
 * Buttons of the mockups: bordered (Скопировать адрес, Запретить), primary (Разрешить один раз,
 * Добавить), quiet for a state (Установлена, Подключён) and a bare toolbar icon (+, ⓘ).
 */
export function Button({ variant = "default", icon, className, children, ...rest }: Props) {
  return (
    <button
      type="button"
      className={[styles.button, styles[variant], className].filter(Boolean).join(" ")}
      {...rest}
    >
      {icon && <Icon name={icon} size={variant === "icon" ? 16 : 13} />}
      {children}
    </button>
  );
}
