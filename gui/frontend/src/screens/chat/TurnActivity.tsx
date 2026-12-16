import { useEffect, useState } from "react";
import type { Activity } from "./turn";
import styles from "./Chat.module.css";

const FRAMES = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏";
const FRAME_MS = 80;
/** Shown instead of the spinner while nothing moves: waiting for the user, or reduced motion. */
const STILL = "⠿";

function text(a: Activity): string {
  switch (a.kind) {
    case "thinking":
      return "думает…";
    case "writing":
      return "пишет…";
    case "calling":
      return `вызывает ${a.server}.${a.tool}…`;
    case "approval":
      return "ждёт подтверждения";
  }
}

function prefersReducedMotion(): boolean {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

/** The line under the feed while a turn runs: what the model does and for how long. */
export function TurnActivity({ activity, startedAt }: { activity: Activity; startedAt: number }) {
  const [still] = useState(prefersReducedMotion);
  const spinning = activity.kind !== "approval" && !still;
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), spinning ? FRAME_MS : 1000);
    return () => clearInterval(timer);
  }, [spinning]);
  // The frame follows the clock, not a counter: a frozen clock gives a steady snapshot.
  const frame = spinning ? FRAMES[Math.floor(now / FRAME_MS) % FRAMES.length] : STILL;
  const seconds = Math.max(0, Math.floor((now - startedAt) / 1000));
  return (
    <div role="status" className={styles.activity}>
      <span className={styles.spinner} aria-hidden>
        {frame}
      </span>
      <span>{text(activity)}</span>
      {/* The live region would read every tick aloud. */}
      <span className={styles.elapsed} aria-hidden>
        {seconds} с
      </span>
    </div>
  );
}
