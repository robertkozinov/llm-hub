import type { ReactNode } from "react";
import { useAppInfo } from "../api/app";
import { ApiError } from "../api/client";
import styles from "./SessionGate.module.css";

/**
 * A browser tab opened without the app's key has no web session: every API request gets 401
 * web_session_required. Instead of a window full of errors it says where to open LLM Hub from.
 */
export function SessionGate({ children }: { children: ReactNode }) {
  const { error } = useAppInfo();
  if (error instanceof ApiError && error.code === "web_session_required") {
    return (
      <div className={styles.gate}>
        <h1>Откройте LLM Hub из меню приложения</h1>
        <p>
          Веб-интерфейс открывается пунктом «Открыть в браузере» в строке меню или по ссылке,
          которую печатает <code>llm-hub --web</code>.
        </p>
      </div>
    );
  }
  return children;
}
