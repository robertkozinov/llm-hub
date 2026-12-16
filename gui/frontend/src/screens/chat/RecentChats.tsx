// «Недавние» in the menu: the core's chats, newest first (task G1 owns this file).
import { NavLink, useLocation } from "react-router";
import { useConversations } from "./queries";
import styles from "./RecentChats.module.css";

export function RecentChats() {
  const { data = [] } = useConversations();
  const location = useLocation();
  return (
    <ul aria-label="Недавние" className={styles.list}>
      {data.map((c) => {
        const to = `/chat/${c.id}`;
        return (
          <li key={c.id}>
            <NavLink
              to={to}
              // The open chat keeps its screen: a new chat in its first turn is not remounted.
              state={location.pathname === to ? location.state : undefined}
              className={styles.item}
            >
              {c.title ?? "Без названия"}
            </NavLink>
          </li>
        );
      })}
    </ul>
  );
}
