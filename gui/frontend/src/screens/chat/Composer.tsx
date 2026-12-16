import { useRef, useState, type KeyboardEvent, type RefObject } from "react";
import type { Skill } from "../../api/types";
import { Icon } from "../../ui/Icon";
import type { PreparedFile } from "./attachments";
import styles from "./Chat.module.css";

const NO_SKILL = "без навыка";

type Props = {
  value: string;
  onChange: (value: string) => void;
  files: PreparedFile[];
  onAttach: (files: FileList) => void;
  onDetach: (index: number) => void;
  fileInput: RefObject<HTMLInputElement | null>;
  /** Why the last files were not attached. */
  attachError: string | null;
  skills: Skill[];
  skill: Skill | undefined;
  /** null — the chat goes without a skill. */
  onPickSkill: (skill: Skill | null) => void;
  running: boolean;
  awaitingApproval: boolean;
  onSend: () => void;
  onStop: () => void;
};

export function Composer({
  value,
  onChange,
  files,
  onAttach,
  onDetach,
  fileInput,
  attachError,
  skills,
  skill,
  onPickSkill,
  running,
  awaitingApproval,
  onSend,
  onStop,
}: Props) {
  const [active, setActive] = useState(0);
  const textarea = useRef<HTMLTextAreaElement>(null);
  const skillQuery = /^\/(\S*)$/.exec(value)?.[1];
  const matching: (Skill | null)[] =
    skillQuery === undefined
      ? []
      : [
          ...(skill && NO_SKILL.includes(skillQuery) ? [null] : []),
          ...skills.filter((s) => s.name.includes(skillQuery)),
        ];
  // A path or an unknown name after «/» leaves no list: then Enter sends, Escape keeps the text.
  const menuOpen = skillQuery !== undefined && !running && matching.length > 0;
  const canSend = !running && (value.trim() !== "" || files.length > 0);

  const pick = (next: Skill | null | undefined) => {
    if (next === undefined) return;
    onPickSkill(next);
    onChange("");
    setActive(0);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // The Enter that commits an IME composition is the composition's; WebKit reports it with
    // isComposing already false, but with keyCode 229.
    if (e.key === "Enter" && (e.nativeEvent.isComposing || e.keyCode === 229)) return;
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      if (canSend) onSend();
    } else if (menuOpen && e.key === "Enter") {
      e.preventDefault();
      pick(matching[active]);
    } else if (e.key === "Enter" && !e.shiftKey && !e.altKey) {
      e.preventDefault();
      if (canSend) onSend();
    } else if (menuOpen && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
      e.preventDefault();
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive((i) => (i + step + matching.length) % Math.max(matching.length, 1));
    } else if (menuOpen && e.key === "Escape") {
      onChange("");
    } else if (e.key === "@") {
      const caret = e.currentTarget.selectionStart;
      const before = value.slice(0, caret);
      // «@» starts a file only as a word of its own, so e-mail addresses stay text.
      if (before === "" || /\s$/.test(before)) {
        e.preventDefault();
        fileInput.current?.click();
      }
    }
  };

  const placeholder = awaitingApproval
    ? "Ожидание подтверждения…"
    : running
      ? "Модель отвечает…"
      : "Сообщение (/ навыки, @ файлы)";

  return (
    <div className={styles.composer} data-running={running || undefined}>
      {menuOpen && (
        <ul role="listbox" aria-label="Навыки" className={styles.menu}>
          {matching.map((s, i) => (
            <li
              key={s?.id ?? "none"}
              role="option"
              aria-selected={i === active}
              className={styles.menuItem}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => pick(s)}
            >
              {s ? (
                <>
                  <span className={styles.skill}>/{s.name}</span>
                  {s.description && <span className={styles.muted}> {s.description}</span>}
                </>
              ) : (
                <span className={styles.muted}>{NO_SKILL}</span>
              )}
            </li>
          ))}
        </ul>
      )}
      {attachError && (
        <p role="alert" className={styles.attachError}>
          {attachError}
        </p>
      )}
      {files.length > 0 && (
        <div className={styles.files}>
          {files.map((f, i) => (
            <span key={i} className={styles.file}>
              <span>@{f.name}</span>
              <button type="button" aria-label={`Убрать ${f.name}`} onClick={() => onDetach(i)}>
                <Icon name="x" size={10} />
              </button>
            </span>
          ))}
        </div>
      )}
      <div className={styles.inputRow}>
        <span className={styles.prompt} aria-hidden>
          ›
        </span>
        <textarea
          ref={textarea}
          aria-label="Сообщение"
          className={styles.input}
          rows={1}
          value={value}
          disabled={running}
          placeholder={placeholder}
          spellCheck={false}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={onKeyDown}
        />
        <input
          ref={fileInput}
          type="file"
          aria-label="Прикрепить файл"
          className="visually-hidden"
          tabIndex={-1}
          multiple
          onChange={(e) => {
            if (e.target.files?.length) onAttach(e.target.files);
            e.target.value = "";
            textarea.current?.focus();
          }}
        />
        {running ? (
          <button type="button" className={styles.stop} aria-label="Остановить" onClick={onStop}>
            <Icon name="stop" size={14} />
          </button>
        ) : (
          <button
            type="button"
            className={styles.send}
            aria-label="Отправить"
            aria-keyshortcuts="Enter Meta+Enter Control+Enter"
            disabled={!canSend}
            onClick={onSend}
          >
            <Icon name="arrow-up" size={15} strokeWidth={2.2} />
          </button>
        )}
      </div>
    </div>
  );
}
