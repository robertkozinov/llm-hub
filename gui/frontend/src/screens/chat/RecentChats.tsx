// «Недавние» in the menu: the core's chats, newest first (task G1 owns this file).
import { useQuery } from "@tanstack/react-query";
import { NavLink } from "react-router";
import { apiList } from "../../api/client";
import type { Conversation } from "../../api/types";
import styles from "./RecentChats.module.css";

export const conversationsKey = ["conversations"] as const;

export function RecentChats() {
  const { data = [] } = useQuery({
    queryKey: conversationsKey,
    queryFn: () => apiList<Conversation>("/api/conversations?limit=50"),
  });
  return (
    <ul aria-label="Недавние" className={styles.list}>
      {data.map((c) => (
        <li key={c.id}>
          <NavLink to={`/chat/${c.id}`} className={styles.item}>
            {c.title ?? "Без названия"}
          </NavLink>
        </li>
      ))}
    </ul>
  );
}
