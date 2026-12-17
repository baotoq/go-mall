import { mkdtemp, rename, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, it, vi } from "vitest";
import { createFlagProvider, fileFlagLoader } from "./feature-flags";

const key = "recommendations.related";
const secret = "a-local-test-rollout-key-at-least-32-bytes";
const config = (enabled: boolean, percent = 100, environment = "test") =>
  JSON.stringify({
    version: 1,
    environment,
    flags: { [key]: { enabled, percent } },
  });

it("loads one immutable snapshot at a time and retains the last good file", async () => {
  const directory = await mkdtemp(join(tmpdir(), "gomall-flags-"));
  try {
    const path = join(directory, "flags.json");
    const pending = join(directory, "pending.json");
    const change = vi.fn();
    const provider = createFlagProvider({
      read: fileFlagLoader(path),
      environment: "test",
      onState: change,
    });
    expect(provider.enabled(key)).toBe(false);

    await writeFile(path, config(true));
    expect(await provider.refresh()).toBe(true);
    const old = provider.snapshot();
    expect(Object.isFrozen(old)).toBe(true);
    expect(Object.isFrozen(old[key])).toBe(true);
    expect(provider.enabled(key)).toBe(true);

    await writeFile(pending, "{malformed");
    await rename(pending, path);
    expect(await provider.refresh()).toBe(false);
    expect(provider.snapshot()).toBe(old);
    expect(provider.enabled(key)).toBe(true);
    expect(change).toHaveBeenLastCalledWith("invalid");

    await writeFile(pending, config(false, 100, "production"));
    await rename(pending, path);
    expect(await provider.refresh()).toBe(false);
    expect(provider.snapshot()).toBe(old);

    await writeFile(pending, config(false));
    await rename(pending, path);
    expect(await provider.refresh()).toBe(true);
    expect(provider.enabled(key, { defaultEnabled: true })).toBe(false);
    expect(old[key]?.enabled).toBe(true);
    expect(change).toHaveBeenLastCalledWith("active");
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});

it("keeps a stable nested rollout cohort across provider restarts", async () => {
  const setup = async (percent: number) => {
    const p = createFlagProvider({
      read: async () => config(true, percent),
      environment: "test",
      rolloutKey: secret,
    });
    expect(await p.refresh()).toBe(true);
    return p;
  };
  const small = await setup(25);
  const smallAgain = await setup(25);
  const large = await setup(75);
  const subjects = Array.from({ length: 100 }, (_, i) => ({
    subject: `test-account-${i}`,
  }));
  const first = subjects.filter((subject) => small.enabled(key, subject));
  expect(first).toEqual(
    subjects.filter((subject) => smallAgain.enabled(key, subject)),
  );
  expect(first.length).toBeGreaterThan(0);
  expect(first.length).toBeLessThan(subjects.length);
  expect(first.every((subject) => large.enabled(key, subject))).toBe(true);
  expect(small.enabled(key, { defaultEnabled: true })).toBe(false);
});

it("preserves preexisting behavior until an explicit valid flag overrides it", async () => {
  const read = vi
    .fn()
    .mockResolvedValueOnce(config(true, 30))
    .mockResolvedValueOnce(config(true, 100));
  const p = createFlagProvider({ environment: "test", read });
  expect(await p.refresh()).toBe(false);
  expect(p.enabled(key, { defaultEnabled: true })).toBe(true);
  expect(p.enabled(key)).toBe(false);
  expect(await p.refresh()).toBe(true);
  expect(p.enabled(key)).toBe(true);
});

it("coalesces simultaneous reloads while leaving the previous generation visible", async () => {
  let finish: (v: string) => void = () => {};
  const read = vi
    .fn()
    .mockResolvedValueOnce(config(true))
    .mockImplementationOnce(
      () =>
        new Promise<string>((resolve) => {
          finish = resolve;
        }),
    );
  const provider = createFlagProvider({ read, environment: "test" });
  await provider.refresh();
  const first = provider.refresh();
  const second = provider.refresh();
  expect(first).toBe(second);
  expect(provider.enabled(key)).toBe(true);
  finish(config(false));
  expect(await first).toBe(true);
  expect(provider.enabled(key)).toBe(false);
  expect(read).toHaveBeenCalledTimes(2);
});
