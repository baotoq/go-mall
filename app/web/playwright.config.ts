import { randomBytes } from "node:crypto";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { defineConfig, devices } from "@playwright/test";
import { webURL } from "./e2e/fixtures";

const profile = process.env.GOMALL_E2E_PROFILE || "default";
if (!["default", "saga", "recovery", "temporal", "pricing"].includes(profile)) {
  throw new Error(`Unknown E2E profile ${profile}`);
}
if (
  ["recovery", "temporal", "pricing"].includes(profile) &&
  process.env.GOMALL_E2E_USE_RUNNING_STACK === "1"
) {
  throw new Error(
    "The selected profile requires a Playwright-managed Aspire stack",
  );
}

const running = process.env.GOMALL_E2E_USE_RUNNING_STACK === "1";
if (!running) {
  process.env.GOMALL_E2E_CATALOG_OPERATOR_PASSWORD ??=
    randomBytes(32).toString("base64url");
}

process.env.GOMALL_E2E_CONTROL_FILE ??= join(
  tmpdir(),
  `gomall-e2e-${randomBytes(12).toString("hex")}.apphost`,
);

export default defineConfig({
  testDir: "./e2e",
  outputDir: `test-results/${profile}`,
  globalSetup: "./e2e/global-setup.ts",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: profile === "default" ? 2 : 1,
  reporter: process.env.CI
    ? [
        ["list"],
        [
          "html",
          { open: "never", outputFolder: `playwright-report/${profile}` },
        ],
      ]
    : "list",
  use: {
    baseURL: webURL,
    launchOptions: {
      executablePath: process.env.GOMALL_E2E_CHROMIUM,
    },
  },
  projects: running
    ? [{ name: "running-stack", testMatch: /running-stack\.spec\.ts$/ }]
    : profile === "default"
      ? [
          {
            name: "chromium",
            testIgnore:
              /(?:-api|grpc|saga|fulfillment|price-policy|recovery|running-stack)\.spec\.ts$/,
            use: { ...devices["Desktop Chrome"], trace: "retain-on-failure" },
          },
          { name: "api", testMatch: /(?:-api|grpc)\.spec\.ts$/ },
        ]
      : [
          {
            name: profile,
            use: profile === "recovery" ? { ...devices["Desktop Chrome"] } : {},
            testMatch:
              profile === "pricing"
                ? /price-policy\.spec\.ts$/
                : profile !== "recovery"
                  ? /(?:saga|fulfillment)\.spec\.ts$/
                  : /recovery\.spec\.ts$/,
          },
        ],
  webServer:
    process.env.GOMALL_E2E_USE_RUNNING_STACK === "1"
      ? undefined
      : {
          command: "node e2e/aspire.mjs",
          url: webURL,
          timeout: 300_000,
          stdout: "pipe",
          gracefulShutdown: { signal: "SIGINT", timeout: 45_000 },
          env: {
            AUTH_SECRET: randomBytes(32).toString("base64"),
            GOMALL_E2E_PROFILE: profile,
          },
        },
});
