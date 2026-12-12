// What figures 6, 14 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { Skill } from "../../api/types";

export const skills: Skill[] = [
  {
    id: 1,
    name: "научный-стиль",
    description: "Академический стиль ответа",
    prompt:
      "Пиши в академическом стиле, от третьего лица, без разговорных оборотов.\n" +
      "Термины при первом упоминании давай с расшифровкой.\n" +
      "Ссылки на источники оформляй в квадратных скобках по ГОСТ Р 7.0.100.\n" +
      "Если не уверен в факте, прямо укажи это.",
    updated_at: "2026-12-11T18:40:00Z",
  },
  {
    id: 2,
    name: "code-review",
    description: "Строгий ревьюер",
    prompt: "Review the diff…",
    updated_at: "2026-12-01T10:00:00Z",
  },
  {
    id: 3,
    name: "translate",
    description: "",
    prompt: "Translate…",
    updated_at: "2026-12-01T10:00:00Z",
  },
  {
    id: 4,
    name: "commit-message",
    description: "",
    prompt: "Write a commit message…",
    updated_at: "2026-12-01T10:00:00Z",
  },
];
