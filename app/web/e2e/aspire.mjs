import { spawn } from "node:child_process";
import {
  copyFile,
  mkdtemp,
  readFile,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import { connect } from "node:net";
import { dirname, join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { orderProxy } from "./order-proxy.mjs";
import { startTemporal } from "./temporal.mjs";

const deploy = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../../../deploy",
);
const original = join(deploy, "aspire");
const offset = Number(process.env.GOMALL_E2E_PORT_OFFSET ?? 0);
if (!Number.isSafeInteger(offset) || offset < 0 || offset > 40000) {
  throw new Error("Invalid GOMALL_E2E_PORT_OFFSET");
}
const temporary = await mkdtemp(join(deploy, ".e2e-"));
const apphost = join(temporary, "apphost.go");
const realmFile = join(temporary, "realm.json");
const flagsFile = join(temporary, "flags.json");

let proxy;
let temporal;
try {
  if (process.env.GOMALL_E2E_PROFILE === "temporal") {
    temporal = await startTemporal(7233 + offset, temporary);
  }
  if (process.env.GOMALL_E2E_PROFILE === "recovery") {
    proxy = await orderProxy(
      8004 + offset,
      join(temporary, "drop-order-response"),
    );
  }
  const config = JSON.parse(
    await readFile(join(original, "aspire.config.json"), "utf8"),
  );
  const http = config.profiles.http;
  const shift = (url) =>
    url.replace(/:(\d+)$/, (_, port) => `:${Number(port) + offset}`);
  http.applicationUrl = shift(http.applicationUrl);
  for (const [key, value] of Object.entries(http.environmentVariables)) {
    http.environmentVariables[key] = shift(value);
  }
  const password = process.env.GOMALL_E2E_CATALOG_OPERATOR_PASSWORD;
  if (!password || password.length < 32)
    throw new Error("Missing ephemeral E2E operator credential");
  const realm = JSON.parse(
    await readFile(join(deploy, "keycloak", "realm-export.json"), "utf8"),
  );
  realm.users.push(
    {
      username: "catalog-e2e@example.invalid",
      email: "catalog-e2e@example.invalid",
      firstName: "Catalog",
      lastName: "Fixture",
      enabled: true,
      emailVerified: true,
      realmRoles: ["gomall-admin", "catalog-admin"],
      credentials: [{ type: "password", value: password, temporary: false }],
    },
    {
      username: "ops-e2e@example.invalid",
      email: "ops-e2e@example.invalid",
      firstName: "Commerce",
      lastName: "Fixture",
      enabled: true,
      emailVerified: true,
      realmRoles: [
        "gomall-admin",
        "order-admin",
        "shipping-admin",
        "review-moderator",
        "returns-admin",
        "promotion-admin",
        "reporting-admin",
      ],
      credentials: [{ type: "password", value: password, temporary: false }],
    },
  );
  await Promise.all([
    copyFile(join(original, "apphost.go"), apphost),
    // The parent is private; the file must be readable by the container UID.
    writeFile(realmFile, JSON.stringify(realm), { mode: 0o644 }),
    writeFile(
      flagsFile,
      JSON.stringify({ version: 1, environment: "test", flags: {} }),
      { mode: 0o600 },
    ),
    copyFile(join(original, "go.mod"), join(temporary, "go.mod")),
    symlink(join(original, "dapr"), join(temporary, "dapr"), "dir"),
    writeFile(join(temporary, "aspire.config.json"), JSON.stringify(config)),
  ]);
  if (process.env.GOMALL_E2E_CONTROL_FILE) {
    await writeFile(process.env.GOMALL_E2E_CONTROL_FILE, apphost, {
      mode: 0o600,
    });
  }

  const cli = process.env.ASPIRE || "aspire";
  const now = Date.now();
  const fixedRates = JSON.stringify(
    [
      {
        display_currency: "EUR",
        effective_at: new Date(now - 60_000),
        expires_at: new Date(now + 3_600_000),
      },
      {
        display_currency: "JPY",
        effective_at: new Date(now - 3_600_000),
        expires_at: new Date(now - 60_000),
      },
    ].map((rate) => ({
      base_currency: "USD",
      numerator: 3,
      denominator: 4,
      ...rate,
    })),
  );
  const aspire = spawn(
    cli,
    ["run", "--apphost", apphost, "--non-interactive", "--nologo"],
    {
      stdio: "inherit",
      env: {
        ...process.env,
        ASPIRE_CLI_TELEMETRY_OPTOUT: "true",
        ASPIRE_DASHBOARD_TELEMETRY_OPTOUT: "true",
        DOTNET_CLI_TELEMETRY_OPTOUT: "1",
        NEXT_TELEMETRY_DISABLED: "1",
        GOMALL_E2E_OWNED_STACK: "1",
        GOMALL_E2E_REALM_FILE: realmFile,
        GOMALL_E2E_FLAGS_FILE: flagsFile,
        GOMALL_E2E_CATALOG_OPERATOR_PASSWORD: "",
        GOMALL_E2E_ORDER_PROXY_URL: proxy?.url ?? "",
        GOMALL_E2E_TEMPORAL_ADDR: temporal?.address ?? "",
        GOMALL_LOCAL_GATEWAY: "1",
        GOMALL_E2E_FIXED_RATES: fixedRates,
        GOMALL_LOCAL_REPORTING: "1",
      },
    },
  );
  let stopping = false;
  const stop = () => {
    if (stopping) return;
    stopping = true;
    aspire.kill("SIGINT");
  };
  process.on("SIGINT", stop);
  process.on("SIGTERM", stop);
  process.exitCode = await new Promise((done, reject) => {
    aspire.once("error", reject);
    aspire.once("exit", (code) => done(code ?? 1));
  });
  if (stopping) await waitForPortsToClose();
} finally {
  proxy?.close();
  await temporal?.stop();
  await rm(temporary, { recursive: true, force: true });
  if (process.env.GOMALL_E2E_CONTROL_FILE) {
    await rm(process.env.GOMALL_E2E_CONTROL_FILE, { force: true });
  }
}

// Aspire can exit before DCP has released its proxies and child processes.
async function waitForPortsToClose() {
  const ports = [
    3000,
    5050,
    5432,
    6379,
    8001,
    8002,
    8003,
    8004,
    8005,
    8007,
    8008,
    8080,
    8013,
    8014,
    8015,
    8016,
    9001,
    9002,
    9003,
    9004,
    13501,
    13502,
    13503,
    13504,
    13505,
    13507,
    13508,
    13513,
    13514,
    13515,
    13516,
    15001,
    15002,
    15003,
    15004,
    15005,
    15006,
    15007,
    15009,
    15010,
    15015,
    15016,
    15017,
    15018,
    15019,
    19129,
    20115,
    8017,
    8024,
    13524,
    15024,
    20001,
    ...(process.env.GOMALL_LOCAL_METRICS === "1"
      ? [20001, 20002, 20003, 20004]
      : []),
  ].map((port) => port + offset);
  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    const open = await Promise.all(ports.map(portOpen));
    if (open.every((listening) => !listening)) return;
    await delay(300);
  }
  const open = (await Promise.all(ports.map(portOpen))).flatMap(
    (listening, i) => (listening ? [ports[i]] : []),
  );
  if (open.length) {
    process.exitCode = 1;
    console.error(
      `Aspire ports still listening after shutdown: ${open.join(", ")}`,
    );
  }
}

function portOpen(port) {
  return new Promise((resolve) => {
    const socket = connect(port, "127.0.0.1");
    socket.once("connect", () => {
      socket.destroy();
      resolve(true);
    });
    socket.once("error", () => resolve(false));
    socket.setTimeout(400, () => {
      socket.destroy();
      resolve(true);
    });
  });
}
