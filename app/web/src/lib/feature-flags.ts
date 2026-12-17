import { createHmac } from "node:crypto";
import { constants } from "node:fs";
import { open } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { z } from "zod";

// Server-only: importing this module into a Client Component is unsupported.
const maxBytes = 16_384;
const environments = z.enum(["development", "test", "staging", "production"]);
const rule = z.strictObject({
  enabled: z.boolean(),
  percent: z.number().int().min(0).max(100),
});
const config = z.strictObject({
  version: z.literal(1),
  environment: environments,
  flags: z.strictObject({ "recommendations.related": rule.optional() }),
});
type Flag = keyof z.infer<typeof config>["flags"];
type Rule = Readonly<z.infer<typeof rule>>;
type Snapshot = Readonly<Partial<Record<Flag, Rule>>>;
type FlagState = "active" | "invalid";
type Evaluation = { subject?: string; defaultEnabled?: boolean };

const empty: Snapshot = Object.freeze({});

export function fileFlagLoader(path: string) {
  return async () => {
    if (!isAbsolute(path)) throw new Error("Flags path must be absolute");
    // The path comes only from operator config, never from API inputs. Don't
    // allow special files (such as named pipes) or unbounded reads to block PDP.
    const file = await open(path, constants.O_RDONLY | constants.O_NONBLOCK);
    try {
      const info = await file.stat();
      if (!info.isFile() || info.size > maxBytes)
        throw new Error("Invalid flags file");
      const buffer = Buffer.alloc(maxBytes + 1);
      let offset = 0;
      while (offset < buffer.length) {
        const { bytesRead } = await file.read(
          buffer,
          offset,
          buffer.length - offset,
          null,
        );
        if (bytesRead === 0) break;
        offset += bytesRead;
      }
      if (offset > maxBytes) throw new Error("Flags file too large");
      return buffer.toString("utf8", 0, offset);
    } finally {
      await file.close();
    }
  };
}

export function createFlagProvider({
  read,
  environment,
  rolloutKey,
  onState,
}: {
  read: () => Promise<string>;
  environment: string;
  rolloutKey?: string;
  onState?: (state: FlagState) => void;
}) {
  const configuredKey =
    rolloutKey && Buffer.byteLength(rolloutKey) >= 32 ? rolloutKey : undefined;
  let current = empty;
  let loaded: string | undefined;
  let state: FlagState | undefined;
  let pending: Promise<boolean> | undefined;

  function notify(next: FlagState, changed = false) {
    if (state !== next || changed) onState?.(next);
    state = next;
  }

  async function refreshOnce() {
    let contents: string;
    let next: Snapshot;
    try {
      contents = await read();
      if (Buffer.byteLength(contents) > maxBytes)
        throw new Error("Flags file too large");
      if (contents === loaded && state === "active") return true;
      const data = config.parse(JSON.parse(contents));
      if (data.environment !== environment)
        throw new Error("Flags environment mismatch");
      const rules: Partial<Record<Flag, Rule>> = {};
      for (const [name, value] of Object.entries(data.flags)) {
        if (!value) continue;
        if (
          value.enabled &&
          value.percent > 0 &&
          value.percent < 100 &&
          !configuredKey
        )
          throw new Error("Partial flags require a rollout key");
        rules[name as Flag] = Object.freeze(value);
      }
      next = Object.freeze(rules);
    } catch {
      notify("invalid");
      return false;
    }

    // Snapshot and entries have no references that a caller can mutate.
    // Swap only after the complete replacement and environment validate.
    const change = loaded !== contents;
    current = next;
    loaded = contents;
    notify("active", change);
    return true;
  }

  return {
    refresh() {
      if (!pending)
        pending = refreshOnce().finally(() => {
          pending = undefined;
        });
      return pending;
    },
    snapshot: () => current,
    enabled(name: Flag, { subject, defaultEnabled = false }: Evaluation = {}) {
      const choice = current[name];
      if (!choice) return defaultEnabled;
      if (!choice.enabled || choice.percent === 0) return false;
      if (choice.percent === 100) return true;
      if (!subject || !configuredKey) return false;
      const sample = createHmac("sha256", configuredKey)
        .update(JSON.stringify([environment, name, subject]))
        .digest()
        .readUInt32BE(0);
      return sample / 0x1_0000_0000 < choice.percent / 100;
    },
  };
}

let runtime:
  | {
      path: string;
      environment: string;
      key?: string;
      lastCheck: number;
      cache: ReturnType<typeof createFlagProvider>;
    }
  | undefined;

export async function featureEnabled(name: Flag, context: Evaluation = {}) {
  const path = process.env.GOMALL_FLAGS_FILE;
  if (!path) return context.defaultEnabled ?? false;
  const environment = process.env.GOMALL_FLAG_ENV || process.env.NODE_ENV;
  const key = process.env.GOMALL_FLAGS_ROLLOUT_KEY;
  if (
    !runtime ||
    runtime.path !== path ||
    runtime.environment !== environment ||
    runtime.key !== key
  ) {
    runtime = {
      path,
      environment,
      key,
      lastCheck: Number.NEGATIVE_INFINITY,
      cache: createFlagProvider({
        read: fileFlagLoader(path),
        environment,
        rolloutKey: key,
        onState: (state) => {
          // Never log subjects, file bytes, paths, secret keys or payloads.
          if (state === "invalid")
            console.warn(
              "gomall feature flags: invalid, retaining previous snapshot",
            );
          else console.info("gomall feature flags: snapshot active");
        },
      }),
    };
  }
  const active = runtime;
  const now = performance.now();
  if (now - active.lastCheck >= 2000) {
    // Share in-flight reloads; time is checked again after the read completes.
    await active.cache.refresh();
    active.lastCheck = performance.now();
  }
  return active.cache.enabled(name, context);
}
