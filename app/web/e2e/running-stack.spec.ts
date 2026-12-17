import { expect, test } from "@playwright/test";
import { catalogURL, webURL } from "./fixtures";

test("the running storefront and public catalog respond without fixture writes", async ({
  request,
}) => {
  await expect(await request.get(webURL)).toBeOK();
  await expect(
    await request.get(`${catalogURL}/v1/products?page_size=1`),
  ).toBeOK();
});
