import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 180_000,
  expect: { timeout: 15_000 },
  outputDir: process.env.E2E_ARTIFACT_DIR
    ? `${process.env.E2E_ARTIFACT_DIR}/playwright`
    : "test-results",
  reporter: [
    ["line"],
    [
      "junit",
      {
        outputFile: process.env.E2E_PLAYWRIGHT_JUNIT
          ? `${process.env.E2E_PLAYWRIGHT_JUNIT}`
          : "playwright-junit.xml",
      },
    ],
  ],
  use: {
    baseURL: process.env.PLAYWRIGHT_BASE_URL,
    storageState:
      process.env.E2E_USE_STORAGE_STATE === "true"
        ? process.env.E2E_RESTART_STORAGE_STATE
        : undefined,
    ignoreHTTPSErrors: true,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    video: "retain-on-failure",
  },
});
