import type { QueryClient } from "@tanstack/react-query";
import { api, apiList } from "../../api/client";
import type { Conversation, NewSkill, Skill, SkillPatch } from "../../api/types";

export const SKILLS = ["skills"] as const;
export const SKILL_USAGE = ["skills", "usage"] as const;

// The core orders skills by name in byte order (SQLite BINARY); the list keeps that order when a
// skill is added or renamed here.
const byName = (a: Skill, b: Skill) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

export const listSkills = async () => (await apiList<Skill>("/api/skills")).sort(byName);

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

/** The core answers a save with the whole skill, so the list is updated from it, not refetched. */
export function putSkill(queryClient: QueryClient, skill: Skill) {
  queryClient.setQueryData<Skill[]>(SKILLS, (old = []) =>
    [...old.filter((s) => s.id !== skill.id), skill].sort(byName),
  );
}

export function dropSkill(queryClient: QueryClient, id: number) {
  queryClient.setQueryData<Skill[]>(SKILLS, (old = []) => old.filter((s) => s.id !== id));
}
