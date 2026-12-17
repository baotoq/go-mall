import { execFile } from "node:child_process";
import { resolve } from "node:path";
import { promisify } from "node:util";
import { test } from "@playwright/test";
import { account, catalogOperator } from "./api";

test("generated gRPC clients exercise all four Go services", async ({
  request,
}) => {
  test.setTimeout(120_000);
  const caller = await account(request);
  const operator = await catalogOperator();
  try {
    await promisify(execFile)(
      "go",
      ["test", "-tags=integration", "-count=1", "-v", "./tests/e2e"],
      {
        cwd: resolve(__dirname, "../../.."),
        env: {
          ...process.env,
          GOMALL_E2E_GRPC_TOKEN: caller.token,
          GOMALL_E2E_CATALOG_TOKEN: operator.token,
          GOMALL_E2E_GRPC_SUB: caller.sub,
        },
        timeout: 100_000,
      },
    );
  } catch (error) {
    const { stdout, stderr } = error as { stdout?: string; stderr?: string };
    throw new Error(`gRPC suite failed\n${stdout ?? ""}${stderr ?? ""}`, {
      cause: error,
    });
  }
});
