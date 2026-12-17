import { afterEach, expect, it, vi } from "vitest";
import { submitReview } from "./review-actions";

const { auth } = vi.hoisted(() => ({ auth: vi.fn() }));
vi.mock("@/auth", () => ({ auth }));
afterEach(() => {
  vi.clearAllMocks();
  vi.unstubAllGlobals();
});
const productId = "833ce108-db2f-48b5-8c92-cbc6a4cd454d";
const input = {
  orderId: "70997da6-3170-43ce-8a52-bef8d1d966d2",
  rating: 5,
  comment: "Easy to pack.",
};
it("requires sign-in and forwards only a validated review with the shopper's token", async () => {
  const send = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  vi.stubGlobal("fetch", send);
  auth.mockResolvedValue(null);
  expect(await submitReview(productId, input)).toMatchObject({
    ok: false,
    signIn: true,
  });
  auth.mockResolvedValue({
    user: { id: "buyer" },
    access_token: "fixture-token",
  });
  expect(await submitReview(productId, { ...input, rating: 6 })).toMatchObject({
    ok: false,
  });
  expect(send).not.toHaveBeenCalled();
  expect(await submitReview(productId, input)).toEqual({ ok: true });
  expect(send.mock.calls[0][1].headers.Authorization).toBe(
    "Bearer fixture-token",
  );
  expect(JSON.parse(send.mock.calls[0][1].body)).toEqual(input);
});
