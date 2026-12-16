import { defineConfig, devices } from "@playwright/test";

const port = 4010;

/**
 * Snapshots of screens on the mock core (MSW in the page), at the size of the mockups:
 * a 960×606 pt window at 2x is the 1920×1212 px of figures 5–16.
 */
export default defineConfig({
  testDir: ".",
  outputDir: "../test-results",
  reporter: [["list"]],
  use: {
    ...devices["Desktop Chrome"],
    baseURL: `http://127.0.0.1:${port}`,
    viewport: { width: 960, height: 606 },
    deviceScaleFactor: 2,
  },
  webServer: {
    command: `npm run dev:mock -- --port ${port}`,
    cwd: "..",
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false,
  },
});
