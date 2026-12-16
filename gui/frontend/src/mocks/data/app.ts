// What figures 9–11, 16 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { AppInfo } from "../../api/app";

const GiB = 1024 ** 3;

export const appInfo: AppInfo = {
  mode: "desktop",
  memory_bytes: 24 * GiB, // 18 GB for models at 0.75, as in figure 11
  gateway: { running: true, port: 4000 },
  llmhub_found: true,
};
