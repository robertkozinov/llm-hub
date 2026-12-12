import { setupServer } from "msw/node";
import { handlers } from "./handlers";

/** The core in Vitest: the same handlers as `npm run dev:mock`, tests add theirs with server.use. */
export const server = setupServer(...handlers);
