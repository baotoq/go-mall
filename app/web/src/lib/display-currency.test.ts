import { expect, it } from "vitest";
import { formatMinorAmount } from "./display-currency";

it("renders localized zero-decimal and fractional minor units", () => {
  expect(formatMinorAmount("5", "JPY", "en-US", 0)).toBe("¥5");
  expect(formatMinorAmount("-3", "USD", "en-US", 2)).toBe("-$0.03");
  expect(formatMinorAmount("24000", "VND", "vi-VN", 0)).toBe("24.000\u00a0₫");
  expect(formatMinorAmount("900719925474099102", "EUR", "en-US", 2)).toBe(
    "€9,007,199,254,740,991.02",
  );
});

it("keeps the catalog usable when an item has a malformed currency", () => {
  expect(formatMinorAmount(2500, "?")).toBe("Price unavailable");
});
