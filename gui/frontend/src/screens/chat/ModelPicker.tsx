import {
  memo,
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import type { Model } from "../../api/types";
import { Icon } from "../../ui/Icon";
import { Parts } from "../../ui/Parts";
import { SearchField } from "../../ui/SearchField";
import { useClickOutside } from "../../ui/useClickOutside";
import { modelLabel } from "./queries";
import styles from "./Chat.module.css";

type Group = { key: string; title: string; models: Model[] };

const FAVORITES = "*favorites";

const label = (m: Model) => modelLabel(m, m.id);

const byName = (a: Model, b: Model) =>
  label(a).localeCompare(label(b), undefined, { sensitivity: "base", numeric: true });

/**
 * Favorites on top, then each provider by its code, models by name. Deprecated models stay out
 * until searched for (ADR 8), except the chat's own.
 */
function groupModels(models: Model[], value: string, query: string): Group[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = models.filter((m) =>
    words.length > 0
      ? words.every((w) => `${m.provider} ${label(m)} ${m.name}`.toLowerCase().includes(w))
      : !m.deprecated || m.id === value,
  );
  const favorites: Model[] = [];
  const providers = new Map<string, Model[]>();
  for (const m of shown) {
    if (m.favorite) favorites.push(m);
    else {
      const list = providers.get(m.provider);
      if (list) list.push(m);
      else providers.set(m.provider, [m]);
    }
  }
  const groups: Group[] = [...providers]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([provider, list]) => ({ key: provider, title: provider, models: list.sort(byName) }));
  return favorites.length > 0
    ? [{ key: FAVORITES, title: "Избранное", models: favorites.sort(byName) }, ...groups]
    : groups;
}

/** Scrolls only the list, never the window around it, as scrollIntoView would. */
function scrollToRow(list: HTMLElement, row: HTMLElement, block: "center" | "nearest") {
  const top = row.offsetTop;
  const bottom = top + row.offsetHeight;
  if (block === "center") {
    list.scrollTop = top - (list.clientHeight - row.offsetHeight) / 2;
  } else if (top < list.scrollTop) {
    list.scrollTop = top;
  } else if (bottom > list.scrollTop + list.clientHeight) {
    list.scrollTop = bottom - list.clientHeight;
  }
}

type RowProps = {
  model: Model;
  id: string;
  index: number;
  current: boolean;
  active: boolean;
  withProvider: boolean;
  onActivate: (index: number) => void;
  onChoose: (id: string) => void;
};

/** One model; memoized, so moving the highlight redraws two rows, not hundreds. */
const ModelRow = memo(function ModelRow({
  model,
  id,
  index,
  current,
  active,
  withProvider,
  onActivate,
  onChoose,
}: RowProps) {
  return (
    <li
      id={id}
      role="option"
      aria-selected={current}
      data-active={active || undefined}
      className={styles.modelOption}
      // Keeps the focus in the search.
      onMouseDown={(e) => e.preventDefault()}
      onMouseMove={() => {
        if (!active) onActivate(index);
      }}
      onClick={() => onChoose(model.id)}
    >
      <span className={styles.check} aria-hidden>
        {current ? "✓" : ""}
      </span>
      <span>
        <Parts
          items={[
            [label(model), current ? "accent" : "text"],
            withProvider && [model.provider, "muted"],
          ]}
        />
      </span>
    </li>
  );
});

/** The open list: mounted on opening, so each opening starts with an empty search. */
function ModelMenu({
  models,
  loading,
  value,
  onChoose,
}: {
  models: Model[];
  loading: boolean;
  value: string;
  onChoose: (id: string) => void;
}) {
  const base = useId();
  const [query, setQuery] = useState("");
  // null — the first model: a search starts from its first match.
  const [active, setActive] = useState<string | null>(value);
  const groups = useMemo(() => groupModels(models, value, query), [models, value, query]);
  const flat = useMemo(() => groups.flatMap((g) => g.models), [groups]);
  const at =
    active === null
      ? 0
      : Math.max(
          flat.findIndex((m) => m.id === active),
          0,
        );
  const optionId = (i: number) => `${base}-option-${i}`;
  const list = useRef<HTMLUListElement>(null);

  const reveal = (i: number, block: "center" | "nearest") => {
    const row = document.getElementById(optionId(i));
    if (list.current && row) scrollToRow(list.current, row, block);
  };

  // Opening and an emptied search come back to the chat's model; a search starts at the top.
  // Hovering never scrolls: the row under the mouse is already in view.
  useLayoutEffect(() => {
    if (query.trim() !== "") {
      if (list.current) list.current.scrollTop = 0;
    } else {
      reveal(at, "center");
    }
    // Only when the search changes (and on opening), not when the highlight moves.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, loading]);

  const activate = useCallback((i: number) => setActive(flat[i]?.id ?? null), [flat]);

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // The Enter that commits an IME composition is the composition's (WebKit: keyCode 229).
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    if ((e.key === "ArrowDown" || e.key === "ArrowUp") && flat.length > 0) {
      e.preventDefault();
      const next = (at + (e.key === "ArrowDown" ? 1 : -1) + flat.length) % flat.length;
      setActive(flat[next]?.id ?? null);
      reveal(next, "nearest");
    } else if (e.key === "Enter") {
      e.preventDefault();
      const id = flat[at]?.id;
      if (id) onChoose(id);
    }
  };

  const note = loading ? "Загрузка моделей…" : flat.length === 0 ? "Ничего не найдено" : null;
  let index = 0;
  return (
    <div className={`${styles.menu} ${styles.modelMenu}`}>
      <SearchField
        role="combobox"
        label="Поиск модели"
        placeholder="Поиск"
        className={styles.modelSearch}
        value={query}
        onChange={(q) => {
          setQuery(q);
          setActive(q.trim() === "" ? value : null);
        }}
        onKeyDown={onKeyDown}
        autoFocus
        aria-expanded
        aria-autocomplete="list"
        aria-controls={`${base}-list`}
        aria-activedescendant={flat.length > 0 ? optionId(at) : undefined}
      />
      <ul
        ref={list}
        id={`${base}-list`}
        role="listbox"
        aria-label="Модели"
        className={styles.modelList}
      >
        {groups.map((g) => (
          <li key={g.key} role="presentation">
            <div id={`${base}-${g.key}`} className={styles.modelGroup}>
              {g.title}
            </div>
            <ul role="group" aria-labelledby={`${base}-${g.key}`} className={styles.modelGroupList}>
              {g.models.map((m) => {
                const i = index++;
                return (
                  <ModelRow
                    key={m.id}
                    model={m}
                    id={optionId(i)}
                    index={i}
                    current={m.id === value}
                    active={i === at}
                    withProvider={g.key === FAVORITES}
                    onActivate={activate}
                    onChoose={onChoose}
                  />
                );
              })}
            </ul>
          </li>
        ))}
      </ul>
      {note && (
        <p role="status" className={`${styles.modelGroup} ${styles.muted}`}>
          {note}
        </p>
      )}
    </div>
  );
}

type Props = {
  models: Model[];
  /** The models have not come yet. */
  loading: boolean;
  value: string;
  onChange: (id: string) => void;
  open: boolean;
  /** Escape is handled by the chat: it closes this list before it stops a turn. */
  onOpenChange: (open: boolean) => void;
};

/** The model button of the title bar (figures 5–8) and its list. */
export function ModelPicker({ models, loading, value, onChange, open, onOpenChange }: Props) {
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const current = models.find((m) => m.id === value);
  useClickOutside(root, open, () => onOpenChange(false));

  const choose = (id: string) => {
    onChange(id);
    onOpenChange(false);
    button.current?.focus();
  };

  return (
    <div ref={root} className={styles.picker}>
      <button
        ref={button}
        type="button"
        className={styles.modelButton}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-keyshortcuts="Meta+K"
        onClick={() => onOpenChange(!open)}
      >
        <span className={styles.dot} aria-hidden />
        {value ? modelLabel(current, value) : "Модель"}
        <Icon name="chevrons-up-down" size={11} className={styles.muted} />
      </button>
      {open && <ModelMenu models={models} loading={loading} value={value} onChoose={choose} />}
    </div>
  );
}
