import type { HttpHandler } from "msw";
import { handlers as app } from "./app";
import { handlers as chat } from "./chat";
import { handlers as log } from "./log";
import { handlers as mcp } from "./mcp";
import { handlers as models } from "./models";
import { handlers as providers } from "./providers";
import { handlers as skills } from "./skills";

/** The mock core: each area's handlers live in their own file, owned by that area's task. */
export const handlers: HttpHandler[] = [
  ...app,
  ...chat,
  ...providers,
  ...models,
  ...mcp,
  ...skills,
  ...log,
];
