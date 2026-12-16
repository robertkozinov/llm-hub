import { useId } from "react";
import type { Skill } from "../../api/types";
import { plural } from "./format";
import { useMcpServers, useProviders } from "../../api/queries";
import { useModels } from "./queries";
import styles from "./Chat.module.css";

// The pixel letters of figure 5: 5 rows, a letter 4–5 cells wide, a cell between letters and
// two between the words.
const LETTERS: Record<string, string[]> = {
  L: ["#...", "#...", "#...", "#...", "####"],
  M: ["#...#", "##.##", "#.#.#", "#...#", "#...#"],
  H: ["#..#", "#..#", "####", "#..#", "#..#"],
  U: ["#..#", "#..#", "#..#", "#..#", ".##."],
  B: ["###.", "#..#", "###.", "#..#", "###."],
};

function logoCells(text: string): { cells: [number, number][]; width: number } {
  const cells: [number, number][] = [];
  let x = 0;
  for (const ch of text) {
    if (ch === " ") {
      x += 1;
      continue;
    }
    const rows = LETTERS[ch] ?? [];
    rows.forEach((row, y) => {
      [...row].forEach((c, dx) => c === "#" && cells.push([x + dx, y]));
    });
    x += (rows[0]?.length ?? 0) + 1;
  }
  return { cells, width: x - 1 };
}

const LOGO = logoCells("LLM HUB");

function Logo() {
  const gradient = useId();
  return (
    <svg
      role="img"
      aria-label="LLM Hub"
      className={styles.logo}
      viewBox={`0 0 ${LOGO.width} 5`}
      preserveAspectRatio="none"
      shapeRendering="crispEdges"
    >
      <defs>
        <linearGradient id={gradient} gradientUnits="userSpaceOnUse" x1="0" x2={LOGO.width}>
          <stop offset="0" className={styles.logoFrom} />
          <stop offset="1" className={styles.logoTo} />
        </linearGradient>
      </defs>
      <path
        fill={`url(#${gradient})`}
        d={LOGO.cells.map(([x, y]) => `M${x} ${y}h1v1h-1z`).join("")}
      />
    </svg>
  );
}

/** «2 провайдера, 3 локальные модели, 2 MCP-сервера»: what the chat can use right now. */
function Summary() {
  const providers = useProviders().data;
  const servers = useMcpServers().data;
  const models = useModels().data;
  if (!providers) return null;
  const withKey = providers.filter((p) => p.kind === "cloud" && p.key === "set").length;
  const local = providers.filter((p) => p.kind === "local").reduce((n, p) => n + p.models, 0);
  const parts = [
    plural(withKey, ["провайдер", "провайдера", "провайдеров"]),
    plural(local, ["локальная модель", "локальные модели", "локальных моделей"]),
  ];
  if (servers) {
    // Not only "running": after serve starts every server is "stopped" until a chat uses it.
    const usable = servers.filter((s) => s.enabled && s.status !== "error").length;
    parts.push(plural(usable, ["MCP-сервер", "MCP-сервера", "MCP-серверов"]));
  }
  // Before the first answer of /api/models the counts would flicker; wait for it.
  if (!models) return null;
  return <p className={styles.summary}>{parts.join(", ")}</p>;
}

type Props = {
  skill: Skill | undefined;
  onSkill: () => void;
  onFile: () => void;
  onModel: () => void;
};

function Hint({
  lead,
  title,
  note,
  onClick,
}: {
  lead: string;
  title: string;
  note: string;
  onClick: () => void;
}) {
  return (
    <button type="button" className={styles.hint} onClick={onClick}>
      <span>
        <span className={styles.hintLead}>{lead}</span>
        {title}
      </span>
      <span className={styles.hintNote}>{note}</span>
    </button>
  );
}

/** Figure 5: the logo, the summary and three hints over the input. */
export function NewChat({ skill, onSkill, onFile, onModel }: Props) {
  return (
    <div className={styles.newChat}>
      <Logo />
      <Summary />
      <div className={styles.hints}>
        <Hint lead="/" title={skill?.name ?? "навык"} note="навык" onClick={onSkill} />
        <Hint lead="@" title="файл" note="прикрепить контекст" onClick={onFile} />
        <Hint lead="⌘K" title=" модель" note="сменить модель" onClick={onModel} />
      </div>
    </div>
  );
}
