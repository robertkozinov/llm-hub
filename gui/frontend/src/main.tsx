import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { createQueryClient } from "./api/queryClient";
import { App } from "./app/App";
import { routes } from "./app/routes";
import { applyTheme, savedTheme, setTheme } from "./theme/theme";
import "./theme/global.css";

async function start() {
  applyTheme(savedTheme());
  // The menu bar's theme choice (internal/tray) comes as a DOM event the Go side dispatches as
  // soon as the page has loaded, the saved choice included: listen before anything is awaited,
  // or that first event is lost.
  window.addEventListener("llmhub:theme", (e) => {
    const choice = (e as CustomEvent<unknown>).detail;
    if (choice === "system" || choice === "light" || choice === "dark") setTheme(choice);
  });
  if (location.protocol === "wails:") {
    // The Wails runtime makes the title bar drag the window (--wails-draggable).
    const script = document.createElement("script");
    script.type = "module";
    script.src = "/wails/runtime.js";
    document.head.append(script);
  }
  if (import.meta.env.MODE === "mock") {
    const { worker } = await import("./mocks/browser");
    await worker.start({ onUnhandledFrame: "bypass", quiet: true });
  }
  const root = document.getElementById("root");
  if (!root) throw new Error("no #root in index.html");
  createRoot(root).render(
    <StrictMode>
      <App router={createBrowserRouter(routes)} queryClient={createQueryClient()} />
    </StrictMode>,
  );
}

void start();
