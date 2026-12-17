import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { type APIRequestContext, expect } from "@playwright/test";
import { PROTOBUF_JSON } from "../src/lib/kratos";
import { catalogURL, localURL, webURL } from "./fixtures";

export const paymentURL = process.env.GOMALL_E2E_PAYMENT_URL ?? localURL(8003);
export const keycloakURL =
  process.env.GOMALL_E2E_KEYCLOAK_URL ?? localURL(8080);

export type Account = { sub: string; token: string };
type RequestOptions = NonNullable<Parameters<APIRequestContext["fetch"]>[1]>;

export async function api(
  request: APIRequestContext,
  url: string,
  options: RequestOptions = {},
  account?: Account,
) {
  try {
    return await request.fetch(url, {
      ...options,
      timeout: options.timeout ?? 5_000,
      headers: {
        Accept: PROTOBUF_JSON,
        ...(options.data === undefined
          ? {}
          : { "Content-Type": PROTOBUF_JSON }),
        ...(account ? { Authorization: `Bearer ${account.token}` } : {}),
        ...options.headers,
      },
    });
  } catch {
    throw new Error(`Request failed: ${options.method ?? "GET"} ${url}`);
  }
}

export async function body<T>(response: Awaited<ReturnType<typeof api>>) {
  expect(
    response.ok(),
    `${response.status()} ${response.url()}: ${response.ok() ? "" : await response.text()}`,
  ).toBe(true);
  return (await response.json()) as T;
}

export function write(method: string, data?: object): RequestOptions {
  return { method, data };
}

export async function account(request: APIRequestContext): Promise<Account> {
  const email = `e2e-${randomUUID()}@example.com`;
  const password = "TestPass123!";
  const register = await request.post("/api/auth/register", {
    headers: { Origin: webURL },
    data: { email, password },
  });
  expect(register.status(), "register fixture account").toBe(200);

  return login(email, password);
}

export function catalogOperator() {
  return fixtureOperator("catalog-e2e@example.invalid");
}

export function commerceOperator() {
  return fixtureOperator("ops-e2e@example.invalid");
}

async function fixtureOperator(email: string): Promise<Account> {
  const host = new URL(keycloakURL);
  const password = process.env.GOMALL_E2E_CATALOG_OPERATOR_PASSWORD;
  if (
    process.env.GOMALL_E2E_USE_RUNNING_STACK === "1" ||
    !password ||
    !["localhost", "127.0.0.1", "[::1]"].includes(host.hostname)
  ) {
    throw new Error(
      "A Playwright-owned local Catalog fixture stack is required",
    );
  }
  return login(email, password);
}

async function login(email: string, password: string): Promise<Account> {
  // Use fetch outside the browser context to keep the token exchange out of traces.
  const response = await fetch(
    `${keycloakURL}/realms/gomall/protocol/openid-connect/token`,
    {
      method: "POST",
      body: new URLSearchParams({
        grant_type: "password",
        client_id: "gomall-frontend",
        client_secret:
          process.env.GOMALL_E2E_KEYCLOAK_CLIENT_SECRET ??
          "dev-secret-change-in-prod",
        username: email,
        password,
      }),
      signal: AbortSignal.timeout(10_000),
    },
  );
  expect(response.status, "obtain development access token").toBe(200);
  const { access_token: token } = (await response.json()) as {
    access_token: string;
  };
  const { sub } = JSON.parse(
    Buffer.from(token.split(".")[1], "base64url").toString(),
  );
  return { sub, token };
}

export function internalToken() {
  if (process.env.GOMALL_E2E_PAYMENT_INTERNAL_TOKEN) {
    return process.env.GOMALL_E2E_PAYMENT_INTERNAL_TOKEN;
  }
  const config = JSON.parse(
    readFileSync(
      resolve(__dirname, "../../../deploy/aspire/dapr/dev-secrets.json"),
      "utf8",
    ),
  );
  return config.secrets.PAYMENT_INTERNAL_TOKEN as string;
}

export function orderInput(userId: string = randomUUID()) {
  return {
    userId,
    sessionId: randomUUID(),
    currency: "USD",
    items: [
      {
        productId: randomUUID(),
        name: "Fixture item",
        priceCents: "1250",
        quantity: 2,
      },
    ],
  };
}

// Keep the SKU alive for asynchronous reservation and release events. The
// isolated E2E stack owns the database and tears it down with the test run.
export async function catalogOrderInput(
  request: APIRequestContext,
  owner: Account,
  stock = 12,
) {
  const input = orderInput(owner.sub);
  const { name, priceCents } = input.items[0];
  const product = await body<{ id: string }>(
    await api(
      request,
      `${catalogURL}/v1/products`,
      write("POST", {
        name,
        slug: `order-${randomUUID()}`,
        currency: input.currency,
        priceCents,
        stock,
      }),
      await catalogOperator(),
    ),
  );
  return { ...input, items: [{ ...input.items[0], productId: product.id }] };
}

export type Order = {
  id: string;
  userId: string;
  status: string;
  totalCents: string;
  paymentId?: string;
};
export type Payment = {
  id: string;
  orderId: string;
  userId: string;
  amountCents: string;
  currency: string;
  status: string;
};
