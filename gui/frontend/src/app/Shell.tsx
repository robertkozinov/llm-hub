import { useEffect, useState } from "react";
import { Outlet, useNavigate } from "react-router";
import { useFollowGateway } from "../api/app";
import { Icon } from "../ui/Icon";
import { SheetHost } from "../ui/Sheet";
import { LLMHubMissing } from "./LLMHubMissing";
import { Sidebar } from "./Sidebar";
import { StatusBarProvider, StatusBarSlot } from "./StatusBar";
import { ToolbarProvider, ToolbarSlot } from "./Toolbar";
import styles from "./Shell.module.css";

/**
 * The window of figure 6: a 44 pt title bar across the whole width (traffic lights, sidebar
 * button, the screen's title and controls), the 200 pt sidebar, the screen.
 */
export function Shell() {
  const [sidebar, setSidebar] = useState(true);
  const [windowEl, setWindowEl] = useState<HTMLDivElement | null>(null);
  const navigate = useNavigate();
  const info = useFollowGateway();

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "n") {
        e.preventDefault();
        void navigate("/chat/new");
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [navigate]);

  return (
    <ToolbarProvider>
      <StatusBarProvider>
        <div
          ref={setWindowEl}
          className={styles.window}
          data-sidebar={sidebar ? "shown" : "hidden"}
        >
          <header className={styles.titlebar}>
            <div className={styles.trafficLights} />
            <button
              type="button"
              className={styles.sidebarToggle}
              aria-label={sidebar ? "Скрыть боковое меню" : "Показать боковое меню"}
              aria-pressed={sidebar}
              onClick={() => setSidebar((shown) => !shown)}
            >
              <Icon name="sidebar" size={14} />
            </button>
            <ToolbarSlot />
          </header>
          <SheetHost value={windowEl}>
            <div className={styles.body}>
              {sidebar && <Sidebar />}
              <main className={styles.main}>
                <div className={styles.screen}>
                  {info.data?.llmhub_found === false ? <LLMHubMissing /> : <Outlet />}
                </div>
                <StatusBarSlot />
              </main>
            </div>
          </SheetHost>
        </div>
      </StatusBarProvider>
    </ToolbarProvider>
  );
}
