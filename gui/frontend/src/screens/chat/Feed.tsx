import { memo, useId, useState, type ReactNode } from "react";
import type { ToolDecision } from "../../api/types";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import type { FeedItem } from "./turn";
import { formatBytes, formatTokens, mainArgument, plural, resultBytes, resultText } from "./format";
import { Markdown } from "./Markdown";
import { preview } from "./preview";
import styles from "./Chat.module.css";
import { Parts } from "../../ui/Parts";

type Tool = FeedItem & { kind: "tool" };

const STATUS = {
  pending: { mark: "…", note: "", tone: styles.muted },
  ok: { mark: "✓", note: "", tone: styles.ok },
  error: { mark: "✗", note: "ошибка", tone: styles.failed },
  denied: { mark: "✗", note: "отказано", tone: styles.failed },
  timeout: { mark: "✗", note: "нет решения", tone: styles.failed },
} as const;

function ToolName({ server, tool }: { server: string; tool: string }) {
  return (
    <>
      <span className={styles.server}>{server}</span>
      <span className={styles.strong}>.{tool}</span>
    </>
  );
}

function ToolCallRow({ item }: { item: Tool }) {
  const [open, setOpen] = useState(false);
  const detailsId = useId();
  const status = STATUS[item.status];
  const details = [
    mainArgument(item.arguments) && ([mainArgument(item.arguments), "text"] as const),
    item.result && ([formatBytes(resultBytes(item.result)), "muted"] as const),
    status.note && ([status.note, "error"] as const),
  ].filter(Boolean);
  return (
    <div className={styles.toolCall}>
      <button
        type="button"
        className={styles.toolRow}
        aria-expanded={open}
        aria-controls={detailsId}
        onClick={() => setOpen((o) => !o)}
      >
        <span className={status.tone}>{status.mark}</span>
        <span className={styles.toolText}>
          <ToolName server={item.server} tool={item.tool} />
          {details.length > 0 && (
            <>
              {" "}
              <Parts items={details} />
            </>
          )}
        </span>
        <Icon name={open ? "chevron-down" : "chevron-right"} size={10} className={styles.chevron} />
      </button>
      {open && (
        <div id={detailsId} className={`${styles.toolDetails} selectable`}>
          <pre>
            {typeof item.arguments === "string"
              ? item.arguments
              : JSON.stringify(item.arguments, null, 2)}
          </pre>
          {item.result && <pre>{resultText(item.result)}</pre>}
        </div>
      )}
    </div>
  );
}

const DIFF_LINES = 200;

/** Figure 8's mark: a shield open at the bottom right, where the question mark stands. */
function ShieldQuestion() {
  return (
    <svg
      width={19}
      height={19}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.8}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={styles.approvalIcon}
      aria-hidden
    >
      <path d="M19.5 12.5V5.8L12 3 4.5 5.8V12c0 4.6 3.3 7.6 7.5 9 .8-.3 1.5-.6 2.2-1" />
      <path d="M16.6 16.3a1.9 1.9 0 1 1 2.7 1.7c-.5.3-.8.7-.8 1.2v.3M18.5 22v.01" />
    </svg>
  );
}

type Decide = (item: Tool, decision: ToolDecision) => Promise<void>;

function ApprovalCard({
  item,
  tokens,
  onDecide,
}: {
  item: Tool;
  tokens: number;
  onDecide: Decide;
}) {
  const titleId = useId();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const shown = preview(item.arguments);
  const decide = async (decision: ToolDecision) => {
    setBusy(true);
    setError(null);
    try {
      await onDecide(item, decision);
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  return (
    <section className={styles.approval} role="region" aria-labelledby={titleId}>
      <header className={styles.approvalHeader}>
        <ShieldQuestion />
        <h2 id={titleId}>Разрешить вызов инструмента?</h2>
        <span className={styles.approvalMeta}>
          <Parts
            items={[
              [`шаг ${item.approvalStep}`, "accent"],
              tokens > 0 && [formatTokens(tokens), "muted"],
            ]}
          />
        </span>
      </header>
      <div className={`${styles.approvalBody} selectable`}>
        <div>
          <ToolName server={item.server} tool={item.tool} />
          {shown.kind === "diff" && (
            <>
              {" "}
              <span className={styles.muted}>path:</span>{" "}
              <span className={styles.strong}>{shown.path}</span>
            </>
          )}
        </div>
        {shown.kind === "diff" ? (
          shown.lines.slice(0, DIFF_LINES).map((line, i) => (
            <div
              key={i}
              className={
                line.op === "+" ? styles.added : line.op === "-" ? styles.removed : styles.muted
              }
            >
              {line.op === " " ? line.text : `${line.op} ${line.text}`}
            </div>
          ))
        ) : (
          <pre className={styles.json}>{shown.text}</pre>
        )}
        {shown.kind === "diff" && shown.lines.length > DIFF_LINES && (
          <div className={styles.muted}>
            … ещё {plural(shown.lines.length - DIFF_LINES, ["строка", "строки", "строк"])}
          </div>
        )}
        {error && (
          <p role="alert" className={styles.failed}>
            {error}
          </p>
        )}
      </div>
      <footer className={styles.approvalActions}>
        <Button disabled={busy} onClick={() => void decide("deny")}>
          Запретить
        </Button>
        <Button disabled={busy} onClick={() => void decide("always")}>
          Разрешать всегда
        </Button>
        <Button variant="primary" disabled={busy} onClick={() => void decide("once")}>
          Разрешить один раз
        </Button>
      </footer>
    </section>
  );
}

/** One item of the feed; a turn's events replace only the items they change. */
const Entry = memo(function Entry({
  item,
  turnTokens,
  onDecide,
}: {
  item: FeedItem;
  turnTokens: number;
  onDecide: Decide;
}) {
  switch (item.kind) {
    case "user":
      return (
        <div className={styles.user}>
          <span className={styles.marker}>›</span> <span>{item.text}</span>
          {item.attachments.map((a, i) => (
            <span key={i} className={styles.attachment}>
              {" "}
              @{a.name}
            </span>
          ))}
        </div>
      );
    case "assistant":
      return (
        <div className={styles.assistant}>
          {item.reasoning && (
            <details className={styles.reasoning}>
              <summary>размышления</summary>
              <p>{item.reasoning}</p>
            </details>
          )}
          {item.text && <Markdown text={item.text} settled={item.settled} />}
        </div>
      );
    case "tool":
      return item.approvalStep !== null ? (
        <ApprovalCard item={item} tokens={turnTokens} onDecide={onDecide} />
      ) : (
        <ToolCallRow item={item} />
      );
    case "error":
      return (
        <div role="alert" className={styles.turnError}>
          <p className={styles.error}>{item.text}</p>
          {item.detail && <p className={styles.muted}>{item.detail}</p>}
          {item.hint && <p>{item.hint}</p>}
        </div>
      );
  }
});

type Props = {
  items: FeedItem[];
  /** Tokens the model generated in the running turn, for the approval card. */
  turnTokens: number;
  onDecide: Decide;
  /** The line of the running turn, under the last message. */
  children?: ReactNode;
};

export function Feed({ items, turnTokens, onDecide, children }: Props) {
  return (
    <div role="log" aria-label="Диалог" className={`${styles.feed} selectable`}>
      {items.map((item) => (
        <Entry
          key={item.key}
          item={item}
          // Only a card waiting for approval shows the turn's tokens; others stay memoized.
          turnTokens={item.kind === "tool" && item.approvalStep !== null ? turnTokens : 0}
          onDecide={onDecide}
        />
      ))}
      {children}
    </div>
  );
}
