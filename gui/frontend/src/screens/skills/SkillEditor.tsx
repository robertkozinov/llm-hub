import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import type { Skill } from "../../api/types";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { createSkill, patchSkill, putSkill } from "./api";
import { changedText, usageText } from "./format";
import styles from "./Skills.module.css";

const DEBOUNCE_MS = 600;

type Field = "name" | "description" | "prompt";
type Fields = Record<Field, string>;
type Errors = Partial<Record<Field | "form", string>>;

const EMPTY: Fields = { name: "", description: "", prompt: "" };
const FIELDS: Field[] = ["name", "description", "prompt"];

function errorsOf(e: unknown): Errors {
  if (e instanceof ApiError) {
    if (e.code === "skill_name_taken") return { name: errorText(e) };
    const param = e.param as Field | undefined;
    if (e.code === "invalid_parameter" && param && FIELDS.includes(param)) {
      return { [param]: errorText(e) };
    }
  }
  return { form: errorText(e) };
}

type Props = {
  /** null — a new skill, created on the first save; then the created one, same editor. */
  skill: Skill | null;
  /** Chats with this skill; undefined while unknown. */
  usage?: number;
  onCreated: (skill: Skill) => void;
  onDelete: () => void;
  /** Edits that the core refused stay here: the screen asks before leaving them. */
  onBlocked: (reason: string | null) => void;
  /** The save made on leaving failed; the editor is gone, so the screen shows it. */
  onSaveError: (message: string) => void;
};

const MISSING: Errors = { name: "Укажите имя навыка.", prompt: "Напишите инструкции навыка." };

/**
 * Name, instructions and description of a skill, saved by themselves 600 ms after the last
 * keystroke. Mounted per skill: leaving it saves what is not saved yet. A new skill keeps the
 * same editor after it is created, so typing during the POST is not lost.
 */
export function SkillEditor({ skill, usage, onCreated, onDelete, onBlocked, onSaveError }: Props) {
  const queryClient = useQueryClient();
  const initial = skill
    ? { name: skill.name, description: skill.description, prompt: skill.prompt }
    : EMPTY;
  const [fields, setFields] = useState<Fields>(initial);
  const [errors, setErrors] = useState<Errors>({});

  // The skill's id once it exists, what the core holds, what the user typed, the pending timer
  // and the queue of saves (a save must not overtake the one before it, or an older text could
  // win). `failed` — the last save was refused; `leaving` — the editor is unmounted.
  const sync = useRef({
    id: skill?.id,
    saved: initial,
    typed: initial,
    timer: 0,
    queue: Promise.resolve(),
    failed: false,
    leaving: false,
  });

  const save = useCallback(() => {
    const s = sync.current;
    window.clearTimeout(s.timer);
    s.timer = 0;
    s.queue = s.queue.then(async () => {
      const values = s.typed;
      const changed = FIELDS.filter((f) => values[f] !== s.saved[f]);
      if (changed.length === 0) return;
      const fail = (errs: Errors) => {
        s.failed = true;
        if (!s.leaving) return setErrors(errs);
        const name = s.saved.name || values.name;
        const what = name ? `Навык /${name}` : "Новый навык";
        onSaveError(`${what} не сохранён: ${Object.values(errs).join(" ")}`);
      };
      const missing = FIELDS.filter((f) => f !== "description" && !values[f].trim());
      if (missing.length > 0) {
        // A new skill waits for both while it is open.
        if (s.id !== undefined || s.leaving)
          fail(Object.fromEntries(missing.map((f) => [f, MISSING[f]])));
        return;
      }
      try {
        if (s.id !== undefined) {
          const patch = Object.fromEntries(changed.map((f) => [f, values[f]]));
          putSkill(queryClient, await patchSkill(s.id, patch));
          s.saved = values;
        } else {
          const created = await createSkill(values);
          s.id = created.id;
          s.saved = values;
          putSkill(queryClient, created);
          // Created on leaving: it joins the list, the user stays where they went.
          if (!s.leaving) onCreated(created);
        }
        s.failed = false;
        setErrors({});
      } catch (e) {
        // The skill was deleted from this screen: its edits go with it.
        if (s.leaving && e instanceof ApiError && e.code === "skill_not_found") return;
        fail(errorsOf(e));
      }
    });
  }, [queryClient, onCreated, onSaveError]);

  // Leaving the skill saves what differs from the core, unless the core already refused it and
  // the user chose to leave it anyway.
  useEffect(() => {
    const s = sync.current;
    s.leaving = false;
    return () => {
      s.leaving = true;
      const dirty = FIELDS.some((f) => s.typed[f] !== s.saved[f]);
      if (dirty && !s.failed) save();
      else window.clearTimeout(s.timer);
    };
  }, [save]);

  const reason = Object.values(errors)[0] ?? null;
  useEffect(() => onBlocked(reason), [reason, onBlocked]);

  function edit(field: Field, value: string) {
    const next = { ...sync.current.typed, [field]: value };
    sync.current.typed = next;
    setFields(next);
    window.clearTimeout(sync.current.timer);
    sync.current.timer = window.setTimeout(save, DEBOUNCE_MS);
  }

  const meta = skill
    ? [usage === undefined ? null : usageText(usage), changedText(skill.updated_at, new Date())]
        .filter(Boolean)
        .join(" · ")
    : "Новый навык сохранится, когда у него будут имя и инструкции.";

  return (
    <section className={styles.editor} aria-label="Навык">
      <FieldError error={errors.name}>
        {(errorId) => (
          <div className={styles.heading}>
            <span aria-hidden>/</span>
            <input
              aria-label="Имя навыка"
              aria-invalid={errors.name ? true : undefined}
              aria-describedby={errorId}
              className={styles.name}
              value={fields.name}
              placeholder="имя-навыка"
              spellCheck={false}
              autoFocus={!skill}
              onChange={(e) => edit("name", e.target.value)}
            />
          </div>
        )}
      </FieldError>
      <p className={styles.meta}>{meta}</p>

      <FieldError error={errors.prompt}>
        {(errorId) => (
          <textarea
            aria-label="Инструкции"
            aria-invalid={errors.prompt ? true : undefined}
            aria-describedby={errorId}
            className={styles.prompt}
            value={fields.prompt}
            placeholder="Инструкции для модели: системный промпт навыка"
            spellCheck={false}
            onChange={(e) => edit("prompt", e.target.value)}
          />
        )}
      </FieldError>

      <h2 className={styles.caption}>Описание</h2>
      <FieldError error={errors.description}>
        {(errorId) => (
          <input
            aria-label="Описание"
            aria-invalid={errors.description ? true : undefined}
            aria-describedby={errorId}
            className={styles.description}
            value={fields.description}
            placeholder="Для чего навык — видно в выборе навыка в чате"
            onChange={(e) => edit("description", e.target.value)}
          />
        )}
      </FieldError>

      <div className={styles.footer}>
        {errors.form ? (
          <p role="alert" className={styles.error}>
            {errors.form}
          </p>
        ) : (
          <p>Изменения сохраняются автоматически.</p>
        )}
        {skill && (
          <Button variant="quiet" className={styles.delete} onClick={onDelete}>
            Удалить навык
          </Button>
        )}
      </div>
    </section>
  );
}

/** A field with its error under it, tied to the field as its description. */
function FieldError({
  error,
  children,
}: {
  error?: string;
  children: (errorId: string | undefined) => ReactNode;
}) {
  const id = useId();
  return (
    <>
      {children(error ? id : undefined)}
      {error && (
        <p id={id} className={styles.error}>
          {error}
        </p>
      )}
    </>
  );
}
