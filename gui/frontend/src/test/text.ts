import type { MatcherFunction } from "@testing-library/react";

/**
 * Matches the innermost element whose whole text is `text`, even when the text is split
 * into coloured spans (ui/Parts), which the plain string matcher of getByText does not see.
 */
export function fullText(text: string): MatcherFunction {
  const norm = (s: string | null | undefined) => (s ?? "").replace(/\s+/g, " ").trim();
  return (_content, element) =>
    !!element &&
    norm(element.textContent) === text &&
    !Array.from(element.children).some((child) => norm(child.textContent) === text);
}
