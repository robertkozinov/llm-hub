// What the approval card shows of a call's arguments (figure 8): a file write as a diff, any
// other call as formatted JSON.
import type { ToolArguments } from "../../api/types";

export type DiffLine = { op: " " | "+" | "-"; text: string };

export type Preview =
  { kind: "diff"; path: string; lines: DiffLine[] } | { kind: "json"; text: string };

const lines = (text: string) => text.split("\n");

/** Lines both texts share at the start and the end are context; the middle is removed/added. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = lines(before);
  const b = lines(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (
    end < a.length - start &&
    end < b.length - start &&
    a[a.length - 1 - end] === b[b.length - 1 - end]
  ) {
    end++;
  }
  return [
    ...a.slice(0, start).map((text) => ({ op: " " as const, text })),
    ...a.slice(start, a.length - end).map((text) => ({ op: "-" as const, text })),
    ...b.slice(start, b.length - end).map((text) => ({ op: "+" as const, text })),
    ...a.slice(a.length - end).map((text) => ({ op: " " as const, text })),
  ];
}

type Edit = { oldText: string; newText: string };

function isEdit(e: unknown): e is Edit {
  return (
    typeof e === "object" &&
    e !== null &&
    typeof (e as Edit).oldText === "string" &&
    typeof (e as Edit).newText === "string"
  );
}

export function preview(args: ToolArguments): Preview {
  if (typeof args === "object" && typeof args.path === "string") {
    if (typeof args.content === "string") {
      return {
        kind: "diff",
        path: args.path,
        lines: lines(args.content).map((text) => ({ op: "+", text })),
      };
    }
    if (Array.isArray(args.edits) && args.edits.every(isEdit)) {
      return {
        kind: "diff",
        path: args.path,
        lines: args.edits.flatMap((e) => lineDiff(e.oldText, e.newText)),
      };
    }
  }
  return {
    kind: "json",
    text: typeof args === "string" ? args : JSON.stringify(args, null, 2),
  };
}
