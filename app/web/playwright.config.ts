import { randomBytes } from "node:crypto";
import { defineConfig, devices } from "@playwright/test";
import { webURL } from "./e2e/fixtures";

export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/global-setup.ts",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: process.env.CI ? 1 : undefined,
  reporter: "list",
  use: {
    baseURL: webURL,
    trace: "on-first-retry",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
  ],
  webServer:
    process.env.GOMALL_E2E_USE_RUNNING_STACK === "1"
      ? undefined
      : {
          command: "make -C ../.. dev ASPIRE_RUN_FLAGS=--non-interactive",
          url: webURL,
          timeout: 300_000,
          gracefulShutdown: { signal: "SIGINT", timeout: 15_000 },
          env: { AUTH_SECRET: randomBytes(32).toString("base64") },
        },
});
