import { catalogURL } from "./fixtures";

export default async function globalSetup() {
  const response = await fetch(`${catalogURL}/v1/admin/seed`, {
    method: "POST",
    signal: AbortSignal.timeout(15_000),
  });
  if (!response.ok) {
    throw new Error(
      `Could not seed the Aspire catalog: ${response.status} ${await response.text()}`,
    );
  }
}
