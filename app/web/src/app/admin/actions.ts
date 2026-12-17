"use server";

import { revalidatePath } from "next/cache";
import { z } from "zod";
import { operator } from "./access";
import { outcome, type Result, request, uuid } from "./request";

const title = z.string().trim().min(1).max(160);
const slug = z
  .string()
  .min(1)
  .max(120)
  .regex(/^[a-z0-9]+(-[a-z0-9]+)*$/);
const text = z.string().trim().max(2000);
const currency = z.string().regex(/^[A-Z]{3}$/);
const count = z.string().regex(/^\d{1,12}$/);
const cents = count.refine((n) => Number(n) > 0);
const image = z
  .string()
  .max(1000)
  .refine((value) => {
    if (!value) return true;
    try {
      return new URL(value).protocol === "https:";
    } catch {
      return false;
    }
  });

export async function perform(
  _previous: Result | null,
  form: FormData,
): Promise<Result> {
  const session = await operator();
  if (!session) return "denied";
  const action = form.get("operation");
  let response: Response | null;
  switch (action) {
    case "save-product": {
      if (!session.roles.has("catalog-admin")) return "denied";
      const target = form.get("id");
      const selected = target ? uuid(target) : null;
      const payload = z
        .object({
          name: title,
          slug,
          description: text,
          priceCents: cents,
          currency,
          categoryId: z.union([z.literal(""), z.uuid()]),
          imageUrl: image,
          theme: z.enum(["light", "dark"]),
        })
        .safeParse(Object.fromEntries(form));
      if ((target && !selected) || !payload.success) return "invalid";
      response = await request(
        session,
        "catalog-admin",
        "catalog",
        selected ? `/v1/products/${selected}` : "/v1/products",
        selected ? "PUT" : "POST",
        selected
          ? { ...payload.data, preserveStock: true }
          : { ...payload.data, stock: 0 },
      );
      break;
    }
    case "save-category": {
      if (!session.roles.has("catalog-admin")) return "denied";
      const target = form.get("id");
      const selected = target ? uuid(target) : null;
      const payload = z
        .object({ name: title, slug, description: text })
        .safeParse(Object.fromEntries(form));
      if ((target && !selected) || !payload.success) return "invalid";
      response = await request(
        session,
        "catalog-admin",
        "catalog",
        selected ? `/v1/categories/${selected}` : "/v1/categories",
        selected ? "PUT" : "POST",
        payload.data,
      );
      break;
    }
    case "moderate-review": {
      if (!session.roles.has("review-moderator")) return "denied";
      const review = uuid(form.get("id"));
      const decision = form.get("decision");
      if (!review || (decision !== "approved" && decision !== "rejected"))
        return "invalid";
      response = await request(
        session,
        "review-moderator",
        "reviews",
        `/v1/moderation/reviews/${review}`,
        "POST",
        { decision },
      );
      break;
    }
    case "issue-coupon": {
      if (!session.roles.has("promotion-admin")) return "denied";
      const payload = z
        .object({
          code: z.string().regex(/^[A-Z0-9][A-Z0-9_-]{2,31}$/),
          currency,
          fixedCents: count,
          basisPoints: count,
          minimumCents: count,
          startsAt: z.iso.datetime({ offset: true }),
          expiresAt: z.iso.datetime({ offset: true }),
          totalLimit: cents,
          perBuyerLimit: cents,
        })
        .safeParse(Object.fromEntries(form));
      if (!payload.success) return "invalid";
      const r = payload.data;
      if (
        (Number(r.fixedCents) === 0) === (Number(r.basisPoints) === 0) ||
        Number(r.basisPoints) > 10000 ||
        Number(r.perBuyerLimit) > Number(r.totalLimit) ||
        Date.parse(r.startsAt) >= Date.parse(r.expiresAt)
      )
        return "invalid";
      response = await request(
        session,
        "promotion-admin",
        "order",
        "/v1/promotions/coupons",
        "POST",
        r,
      );
      break;
    }
    case "approve-return":
    case "receive-return": {
      if (!session.roles.has("returns-admin")) return "denied";
      const target = uuid(form.get("id"));
      if (!target || form.get("confirm") !== "on") return "invalid";
      const operation = action === "receive-return" ? "receive" : "approve";
      response = await request(
        session,
        "returns-admin",
        "returns",
        `/v1/returns/${target}/${operation}`,
        "POST",
      );
      break;
    }
    default:
      return "invalid";
  }
  const result = outcome(response);
  if (result === "ok") revalidatePath("/admin");
  return result;
}
