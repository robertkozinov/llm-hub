import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import type { Skill } from "../../api/types";
import { ScreenToolbar } from "../../app/Toolbar";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Sheet } from "../../ui/Sheet";
import { SKILL_USAGE, SKILLS, deleteSkill, dropSkill, listSkills, skillUsage } from "./api";
import { SkillEditor } from "./SkillEditor";
import styles from "./Skills.module.css";

type Selection = number | "new" | null;

const MINUTE = 60_000;

/** Figure 14: skills on the left, the open one on the right. */
export default function SkillsScreen() {
  const queryClient = useQueryClient();
  const skills = useQuery({ queryKey: SKILLS, queryFn: listSkills });
  const usage = useQuery({ queryKey: SKILL_USAGE, queryFn: skillUsage, staleTime: MINUTE });
  const [selected, setSelected] = useState<Selection>(null);
  // A new skill keeps its editor after it is created: the editor's key is the draft's number.
  const [draft, setDraft] = useState({ n: 0, id: null as number | null });
  const [deleting, setDeleting] = useState(false);
  const [blocked, setBlocked] = useState<string | null>(null);
  const [leavingTo, setLeavingTo] = useState<Selection | undefined>(undefined);
  const [saveError, setSaveError] = useState<string | null>(null);

  const list = skills.data ?? [];
  // Nothing chosen, or the chosen one is gone: the first skill is open.
  const current: Skill | "new" | undefined =
    selected === "new" ? "new" : (list.find((s) => s.id === selected) ?? list[0]);
  const fromDraft = current === "new" || (current !== undefined && current.id === draft.id);

  function leave(to: Selection) {
    setLeavingTo(undefined);
    setBlocked(null);
    setSaveError(null);
    setDraft((d) => ({ n: to === "new" ? d.n + 1 : d.n, id: null }));
    setSelected(to);
  }

  /** Edits the core refused are not left silently: the user confirms. */
  function open(to: Selection) {
    if (blocked) setLeavingTo(to);
    else leave(to);
  }

  const remove = useMutation({
    mutationFn: deleteSkill,
    onSuccess: (_, id) => {
      dropSkill(queryClient, id);
      setDeleting(false);
      leave(null);
    },
  });

  const onCreated = useCallback((skill: Skill) => {
    setSelected(skill.id);
    setDraft((d) => ({ ...d, id: skill.id }));
  }, []);

  return (
    <>
      <ScreenToolbar
        title="Навыки"
        actions={
          <Button variant="icon" icon="plus" aria-label="Новый навык" onClick={() => open("new")} />
        }
      />
      {(skills.isError || saveError) && (
        <p role="alert" className={styles.screenError}>
          {saveError ?? errorText(skills.error)}
        </p>
      )}
      <div className={styles.screen}>
        {skills.isSuccess && (
          <ul className={styles.list} aria-label="Навыки">
            {list.map((s) => (
              <li key={s.id}>
                <SkillButton name={s.name} current={s === current} onClick={() => open(s.id)} />
              </li>
            ))}
            {current === "new" && (
              <li>
                <SkillButton name="" current onClick={() => {}} />
              </li>
            )}
          </ul>
        )}
        {current && (
          <SkillEditor
            key={fromDraft ? `draft-${draft.n}` : current.id}
            skill={current === "new" ? null : current}
            usage={current !== "new" && usage.data ? (usage.data.get(current.id) ?? 0) : undefined}
            onCreated={onCreated}
            onDelete={() => setDeleting(true)}
            onBlocked={setBlocked}
            onSaveError={setSaveError}
          />
        )}
      </div>
      <Sheet
        open={leavingTo !== undefined}
        title="Изменения не сохранены"
        description="Если уйти, правки этого навыка пропадут."
        onClose={() => setLeavingTo(undefined)}
        actions={
          <>
            <Button onClick={() => setLeavingTo(undefined)}>Остаться</Button>
            <Button variant="primary" onClick={() => leave(leavingTo ?? null)}>
              Уйти
            </Button>
          </>
        }
      >
        <p className={styles.error}>{blocked}</p>
      </Sheet>
      {current && current !== "new" && (
        <Sheet
          open={deleting}
          title={`Удалить навык /${current.name}?`}
          description="Чаты с этим навыком останутся, но без навыка."
          onClose={() => {
            setDeleting(false);
            remove.reset();
          }}
          actions={
            <>
              <Button onClick={() => setDeleting(false)}>Отмена</Button>
              <Button
                variant="primary"
                disabled={remove.isPending}
                onClick={() => remove.mutate(current.id)}
              >
                Удалить
              </Button>
            </>
          }
        >
          {remove.isError && (
            <p role="alert" className={styles.error}>
              {errorText(remove.error)}
            </p>
          )}
        </Sheet>
      )}
    </>
  );
}

function SkillButton({
  name,
  current,
  onClick,
}: {
  name: string;
  current: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className={styles.item}
      aria-current={current ? "true" : undefined}
      onClick={onClick}
    >
      <span className={styles.slash}>/</span>
      {name || <span className={styles.untitled}>новый-навык</span>}
    </button>
  );
}
