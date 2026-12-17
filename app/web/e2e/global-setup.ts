import { execFile } from "node:child_process";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { promisify } from "node:util";
import { expect, request as playwrightRequest } from "@playwright/test";
import {
  account,
  api,
  catalogOperator,
  keycloakURL,
  paymentURL,
  write,
} from "./api";
import { cartURL, catalogURL, localURL, orderURL, webURL } from "./fixtures";

async function captureAspireLogs() {
  const control = process.env.GOMALL_E2E_CONTROL_FILE;
  if (
    !process.env.CI ||
    !control ||
    process.env.GOMALL_E2E_USE_RUNNING_STACK === "1"
  )
    return;
  const apphost = await readFile(control, "utf8");
  const output = resolve(
    "test-results",
    process.env.GOMALL_E2E_PROFILE || "default",
    "aspire",
  );
  await mkdir(output, { recursive: true });
  const run = promisify(execFile);
  await Promise.allSettled(
    [
      "web",
      "catalog",
      "cart",
      "payment",
      "order",
      "order-dapr",
      "payment-dapr",
    ].map(async (resource) => {
      const { stdout, stderr } = await run(
        process.env.ASPIRE || "aspire",
        ["logs", resource, "--apphost", apphost, "--non-interactive"],
        { timeout: 8_000, maxBuffer: 2_000_000 },
      );
      const sanitized = (stdout + stderr)
        .replace(/eyJ[\w-]+\.[\w-]+\.[\w-]+/g, "[REDACTED]")
        .replace(/([?&]t=)[a-z0-9]+/gi, "$1[REDACTED]")
        .replace(
          /((?:X-Internal-Token|Authorization|client_secret)\s*[:=]\s*)[^\r\n]+/gi,
          "$1[REDACTED]",
        );
      await writeFile(resolve(output, `${resource}.log`), sanitized);
    }),
  );
}

export default async function globalSetup() {
  if (process.env.GOMALL_E2E_USE_RUNNING_STACK === "1") return;
  const endpoints = [
    cartURL,
    catalogURL,
    orderURL,
    paymentURL,
    ...[8005, 8007, 8008, 8013, 8014, 8015, 8016, 8017, 8024].map(localURL),
  ].map((url) => `${url}/healthz`);
  endpoints.push(`${keycloakURL}/realms/gomall/protocol/openid-connect/certs`);
  await Promise.all(
    endpoints.map(async (url) => {
      await expect
        .poll(
          async () => {
            try {
              return (await fetch(url, { signal: AbortSignal.timeout(2_000) }))
                .status;
            } catch (error) {
              return String(error);
            }
          },
          { message: `Wait for ${url}`, timeout: 45_000 },
        )
        .toBe(200);
    }),
  );
  if (
    ["saga", "recovery", "temporal"].includes(
      process.env.GOMALL_E2E_PROFILE ?? "",
    )
  ) {
    // Empty checkout is rejected during validation with an enabled worker.
    const request = await playwrightRequest.newContext({ baseURL: webURL });
    try {
      const owner = await account(request);
      const response = await api(
        request,
        `${orderURL}/v1/orders/checkout`,
        write("POST", {}),
        owner,
      );
      if (response.status() !== 400)
        throw new Error(
          `Expected enabled saga profile, got checkout HTTP ${response.status()}`,
        );
    } finally {
      await request.dispose();
    }
    return captureAspireLogs;
  }
  // Complete the imported operator's first login before the parallel HTTP
  // and gRPC workers request independent tokens for that same account.
  await catalogOperator();
  const response = await fetch(`${catalogURL}/v1/admin/seed`, {
    method: "POST",
    signal: AbortSignal.timeout(15_000),
  });
  if (!response.ok) {
    throw new Error(
      `Could not seed the Aspire catalog: ${response.status} ${await response.text()}`,
    );
  }
  return captureAspireLogs;
}
