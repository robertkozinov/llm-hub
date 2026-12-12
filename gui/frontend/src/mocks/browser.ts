import { setupWorker } from "msw/browser";
import { handlers } from "./handlers";

/** The core in the browser for `npm run dev:mock` and Playwright snapshots. */
export const worker = setupWorker(...handlers);
