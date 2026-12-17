import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { deleteAddress, saveAddress, saveProfile } from "../actions";
import AccountPage from "../page";

const { auth, revalidatePath } = vi.hoisted(() => ({
  auth: vi.fn(),
  revalidatePath: vi.fn(),
}));
vi.mock("@/auth", () => ({ auth }));
vi.mock("next/cache", () => ({ revalidatePath }));
vi.mock("next/navigation", () => ({
  redirect: (path: string) => {
    throw new Error(path);
  },
}));

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
});

const address = {
  id: "0188abdc-27d4-73a2-a269-1789949545a2",
  recipient: "Example",
  line1: "Sample lane",
  line2: "",
  city: "Example",
  postalCode: "",
  region: "",
  country: "VN",
};

it("requires a current session on reads and mutations", async () => {
  auth.mockResolvedValue(null);
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(AccountPage()).rejects.toThrow("/signin?callbackUrl=/account");
  await expect(saveProfile(new FormData())).rejects.toThrow(
    "/signin?callbackUrl=/account",
  );
  expect(fetch).not.toHaveBeenCalled();
});

it("shows only the signed-in profile and saved addresses", async () => {
  auth.mockResolvedValue({ access_token: "test-token" });
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) =>
      Response.json(
        String(input).endsWith("/addresses")
          ? { addresses: [address] }
          : { displayName: "Demo", locale: "vi-VN" },
      ),
    );
  render(await AccountPage());
  expect(screen.getByDisplayValue("Demo")).toBeDefined();
  expect(screen.getByDisplayValue("Sample lane")).toBeDefined();
  for (const [, options] of fetch.mock.calls) {
    expect(options).toMatchObject({
      cache: "no-store",
      headers: { Authorization: "Bearer test-token" },
    });
  }
});

it("only sends allowed address fields to a fixed, validated endpoint", async () => {
  auth.mockResolvedValue({ access_token: "test-token" });
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockResolvedValue(new Response(null, { status: 204 }));
  const form = new FormData();
  const { id, ...fields } = address;
  for (const [name, value] of Object.entries(fields)) form.set(name, value);
  form.set("userId", "ignored");
  await expect(saveAddress(form)).resolves.toEqual({ ok: true });
  form.set("id", id);
  await expect(saveAddress(form)).resolves.toEqual({ ok: true });
  await expect(deleteAddress(form)).resolves.toEqual({ ok: true });
  form.set("id", "../other");
  await expect(deleteAddress(form)).resolves.toMatchObject({ ok: false });
  expect(fetch).toHaveBeenCalledTimes(3);
  expect(fetch.mock.calls.map(([, options]) => options?.method)).toEqual([
    "POST",
    "PUT",
    "DELETE",
  ]);
  expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual(fields);
  expect(String(fetch.mock.calls[1][0])).toMatch(
    new RegExp(`/v1/me/addresses/${id}$`),
  );
  expect(revalidatePath).toHaveBeenCalledTimes(3);
});

it("reports a save failure rather than claiming success", async () => {
  auth.mockResolvedValue({ access_token: "test-token" });
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(null, { status: 503 }),
  );
  const form = new FormData();
  form.set("displayName", "Demo");
  form.set("locale", "en");
  await expect(saveProfile(form)).resolves.toMatchObject({ ok: false });
  expect(revalidatePath).not.toHaveBeenCalled();
});
