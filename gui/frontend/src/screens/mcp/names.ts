import type { CatalogEntry, PackageType } from "../../api/types";
import type { IconName } from "../../ui/Icon";

/** api.md section 4: the model sees tools as <server>__<tool>, so no "_" in the name. */
export const SERVER_NAME = /^[A-Za-z0-9][A-Za-z0-9-]{0,31}$/;

/** «io.github.modelcontextprotocol/server-filesystem» → «filesystem», as figure 12 names them. */
export function shortName(registryName: string): string {
  const last = registryName.slice(registryName.lastIndexOf("/") + 1);
  return last.replace(/^(mcp-server-|server-)/, "").replace(/(-mcp-server|-mcp)$/, "") || last;
}

/** A valid server name to start the install sheet with. */
export function suggestedName(entry: CatalogEntry): string {
  return shortName(entry.registry_name)
    .replace(/[^A-Za-z0-9-]+/g, "-")
    .replace(/^-+/, "")
    .slice(0, 32);
}

const packageLabels: Record<PackageType, string> = {
  npm: "npm",
  pypi: "PyPI",
  remote: "HTTP",
  "": "",
};

export function packageLabel(type: PackageType): string {
  return packageLabels[type];
}

const icons: [RegExp, IconName][] = [
  [/github/, "github"],
  [/git/, "git-branch"],
  [/file|folder|fs/, "folder"],
  [/fetch|web|browser|http/, "globe"],
  [/time|clock/, "clock"],
  [/memory|knowledge/, "brain"],
  [/remote/, "cloud"],
];

export function iconFor(name: string): IconName {
  const lower = name.toLowerCase();
  return icons.find(([re]) => re.test(lower))?.[1] ?? "plug";
}

export function toolsCount(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return `${n} инструмент`;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return `${n} инструмента`;
  return `${n} инструментов`;
}
