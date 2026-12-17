import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ProductReviews } from "./product-reviews";

const { submitReview } = vi.hoisted(() => ({ submitReview: vi.fn() }));
vi.mock("@/app/products/review-actions", () => ({ submitReview }));
afterEach(() => vi.clearAllMocks());
const productId = "833ce108-db2f-48b5-8c92-cbc6a4cd454d";
const orderId = "70997da6-3170-43ce-8a52-bef8d1d966d2";

it("shows approved ratings and holds a new submission for moderation", async () => {
  const user = userEvent.setup();
  submitReview.mockResolvedValue({ ok: true });
  render(
    <ProductReviews
      signedIn
      productId={productId}
      summary={{
        count: 2,
        average: 4.5,
        reviews: [{ id: orderId, rating: 4, comment: "Easy to pack." }],
      }}
    />,
  );
  expect(screen.getByText("Easy to pack.")).toBeDefined();
  expect(screen.getByText(/4.5 out of 5/)).toBeDefined();
  await user.click(screen.getByText("Write a review"));
  await user.type(screen.getByLabelText("Order ID"), orderId);
  await user.click(screen.getByRole("radio", { name: "5 stars" }));
  await user.type(
    screen.getByLabelText("Your review"),
    "Good for a paper filter.",
  );
  await user.click(screen.getByRole("button", { name: "Submit review" }));
  expect(
    await screen.findByText("Review submitted for moderation."),
  ).toBeDefined();
  expect(submitReview).toHaveBeenCalledWith(productId, {
    orderId,
    rating: 5,
    comment: "Good for a paper filter.",
  });
  expect(screen.queryByText("Good for a paper filter.")).toBeNull();
});
it("distinguishes an unavailable service from a product with no reviews", () => {
  const view = render(
    <ProductReviews signedIn productId={productId} summary={null} />,
  );
  expect(screen.getByText(/temporarily unavailable/)).toBeDefined();
  view.rerender(
    <ProductReviews
      signedIn
      productId={productId}
      summary={{ count: 0, average: 0, reviews: [] }}
    />,
  );
  expect(screen.getByText("No reviews yet.")).toBeDefined();
});
