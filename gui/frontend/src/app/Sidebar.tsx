import { NavLink } from "react-router";
import { RecentChats } from "../screens/chat/RecentChats";
import { Icon, type IconName } from "../ui/Icon";
import styles from "./Shell.module.css";

function Item({ to, icon, label }: { to: string; icon: IconName; label: string }) {
  return (
    <NavLink to={to} end className={styles.navItem}>
      <Icon name={icon} />
      <span>{label}</span>
    </NavLink>
  );
}

/** The menu of figure 6. */
export function Sidebar() {
  return (
    <nav aria-label="Разделы" className={styles.sidebar}>
      <NavLink to="/chat/new" end className={styles.navItem} aria-keyshortcuts="Meta+N">
        <Icon name="plus-square" />
        <span>Новый чат</span>
        <kbd className={styles.kbd} aria-hidden>
          ⌘N
        </kbd>
      </NavLink>

      <h2 className={styles.section}>Недавние</h2>
      <RecentChats />

      <h2 className={styles.section}>Ресурсы</h2>
      <Item to="/providers" icon="key" label="Провайдеры" />
      <Item to="/models" icon="cpu" label="Модели" />
      <Item to="/mcp" icon="plug" label="MCP" />
      <Item to="/skills" icon="slash" label="Навыки" />

      <h2 className={styles.section}>Обзор</h2>
      <Item to="/log" icon="chart" label="Журнал" />
    </nav>
  );
}
