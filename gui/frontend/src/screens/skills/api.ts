import type { QueryClient } from "@tanstack/react-query";
import { skillsKey } from "../../api/queries";
import { api, apiList } from "../../api/client";
import type { Conversation, NewSkill, Skill, SkillPatch } from "../../api/types";

export const createSkill = (skill: NewSkill) =>
  api<Skill>("/api/skills", { method: "POST", json: skill });

export const patchSkill = (id: number, patch: SkillPatch) =>
  api<Skill>(`/api/skills/${id}`, { method: "PATCH", json: patch });

export const deleteSkill = (id: number) =>
  api<undefined>(`/api/skills/${id}`, { method: "DELETE" });

const PAGE = 200;

/** How many chats use each skill: the core has no such count, so all chats are walked. */
export async function skillUsage(): Promise<Map<number, number>> {
  const counts = new Map<number, number>();
  let before: number | undefined;
  for (;;) {
    const query = `limit=${PAGE}${before === undefined ? "" : `&before=${before}`}`;
    const page = await apiList<Conversation>(`/api/conversations?${query}`);
    for (const c of page) {
      if (c.skill_id !== null) counts.set(c.skill_id, (counts.get(c.skill_id) ?? 0) + 1);
    }
    if (page.length < PAGE) return counts;
    before = page[page.length - 1]?.id;
  }
}

/**
 * The core answers a save with the whole skill, so the list is updated from it, not refetched;
 * useSkills keeps it sorted.
 */
export function putSkill(queryClient: QueryClient, skill: Skill) {
  queryClient.setQueryData<Skill[]>(skillsKey, (old = []) => [
    ...old.filter((s) => s.id !== skill.id),
    skill,
  ]);
}

export function dropSkill(queryClient: QueryClient, id: number) {
  queryClient.setQueryData<Skill[]>(skillsKey, (old = []) => old.filter((s) => s.id !== id));
}
