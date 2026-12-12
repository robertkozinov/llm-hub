// Skills (task G4 owns this file).
import { http, HttpResponse, type HttpHandler } from "msw";
import type { NewSkill, SkillPatch } from "../../api/types";
import { skills } from "../data/skills";
import { apiError, list, noContent } from "./respond";

const notFound = () => apiError(404, "skill_not_found", "skill not found");

function taken(name: string | undefined, exceptId?: number) {
  return skills.some((s) => s.name === name?.trim() && s.id !== exceptId);
}

export const handlers: HttpHandler[] = [
  http.get("/api/skills", () => list(skills)),
  http.post("/api/skills", async ({ request }) => {
    const body = (await request.json()) as NewSkill;
    if (!body.name?.trim()) return apiError(400, "invalid_parameter", "name is empty", "name");
    if (!body.prompt?.trim())
      return apiError(400, "invalid_parameter", "prompt is empty", "prompt");
    if (taken(body.name)) return apiError(409, "skill_name_taken", "skill name is taken");
    return HttpResponse.json(
      {
        id: 100,
        name: body.name.trim(),
        description: body.description ?? "",
        prompt: body.prompt.trim(),
        updated_at: new Date().toISOString(),
      },
      { status: 201 },
    );
  }),
  http.patch("/api/skills/:id", async ({ params, request }) => {
    const skill = skills.find((s) => String(s.id) === params.id);
    if (!skill) return notFound();
    const patch = (await request.json()) as SkillPatch;
    if (patch.name !== undefined && taken(patch.name, skill.id)) {
      return apiError(409, "skill_name_taken", "skill name is taken");
    }
    return HttpResponse.json({ ...skill, ...patch, updated_at: new Date().toISOString() });
  }),
  http.delete("/api/skills/:id", ({ params }) =>
    skills.some((s) => String(s.id) === params.id) ? noContent() : notFound(),
  ),
];
