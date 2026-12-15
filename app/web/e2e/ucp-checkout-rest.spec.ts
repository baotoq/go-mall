import { expect, test } from "@playwright/test";

import { createCart, orderURL } from "./fixtures";

test.describe("UCP Checkout REST flow", () => {
  test("full checkout flow: create → provide checkout details → complete", async ({
    request,
  }) => {
    const cartSessionId = await createCart(request);

    // 1. Create checkout
    const createRes = await request.post("/api/ucp/checkout", {
      data: { cart_session_id: cartSessionId, currency: "USD" },
      headers: { "Content-Type": "application/json" },
    });
    expect(createRes.status()).toBe(201);

    const createBody = await createRes.json();
    expect(createBody.session_id).toBeTruthy();
    expect(createBody.status).toBe("incomplete");
    const sessionId = createBody.session_id;

    // 2. PATCH the required details → ready_for_complete
    const patchRes = await request.patch(`/api/ucp/checkout/${sessionId}`, {
      data: {
        buyer: { email: "e2e-test@example.com" },
        shipping_address: {
          line1: "123 Main St",
          city: "Springfield",
          state: "IL",
          postal_code: "62701",
          country: "US",
        },
        payment: { card_number: "4242424242424242", exp: "12/30", cvc: "123" },
      },
      headers: {
        "Content-Type": "application/json",
        "X-UCP-Session": sessionId,
      },
    });
    expect(patchRes.status()).toBe(200);
    const patchBody = await patchRes.json();
    expect(patchBody.status).toBe("ready_for_complete");

    // 3. Complete checkout → creates Go order
    const completeRes = await request.post(
      `/api/ucp/checkout/${sessionId}?action=complete`,
      {
        data: {},
        headers: {
          "Content-Type": "application/json",
          "X-UCP-Session": sessionId,
        },
      },
    );
    expect(completeRes.status()).toBe(200);
    const completeBody = await completeRes.json();
    expect(completeBody.status).toBe("completed");

    const orderResponse = await request.get(`${orderURL}/v1/orders`, {
      params: { user_id: "guest", page_size: 100 },
    });
    await expect(orderResponse).toBeOK();
    const { orders } = await orderResponse.json();
    expect(orders).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ sessionId: cartSessionId }),
      ]),
    );
  });
});
