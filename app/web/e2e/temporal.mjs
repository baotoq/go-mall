import { execFile, spawn } from "node:child_process";
import { createServer } from "node:net";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);

export async function startTemporal(port, directory) {
  const address = `127.0.0.1:${port}`;
  const namespace = "gomall-e2e";
  // Never attach to an existing Temporal instance or reuse its namespace.
  await new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(port, "127.0.0.1", () => server.close(resolve));
  });
  const bin = process.env.GOMALL_E2E_TEMPORAL_BIN || "temporal";
  const child = spawn(
    bin,
    [
      "server",
      "start-dev",
      "--headless",
      "--ui-disable-news-fetch",
      "--ip",
      "127.0.0.1",
      "--port",
      String(port),
      "--namespace",
      namespace,
      "--db-filename",
      join(directory, "temporal.sqlite"),
    ],
    { stdio: "inherit" },
  );
  let exited = false;
  const ended = new Promise((resolve) => {
    child.once("error", (error) => {
      exited = true;
      resolve(error);
    });
    child.once("exit", (code) => {
      exited = true;
      resolve(new Error(`Temporal exited: ${code}`));
    });
  });
  async function stop() {
    if (exited) return;
    child.kill("SIGTERM");
    const timeout = setTimeout(() => child.kill("SIGKILL"), 4000);
    timeout.unref();
    try {
      await ended;
    } finally {
      clearTimeout(timeout);
    }
  }
  const deadline = Date.now() + 30_000;
  try {
    while (Date.now() < deadline) {
      if (exited) throw await ended;
      try {
        await exec(
          bin,
          [
            "operator",
            "namespace",
            "describe",
            "--address",
            address,
            "--namespace",
            namespace,
          ],
          { timeout: 2000 },
        );
        if (exited) throw await ended;
        return { address, stop };
      } catch {
        if (exited) throw await ended;
        await delay(250);
      }
    }
    throw new Error(
      `Owned Temporal namespace did not become ready at ${address}`,
    );
  } catch (error) {
    await stop();
    throw error;
  }
}
