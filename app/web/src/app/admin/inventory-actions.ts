"use server";

import { revalidatePath } from "next/cache";
import { z } from "zod";
import { operator } from "./access";
import { data, outcome, request, uuid } from "./request";

const limit = 2_147_483_647;

export async function adjustInventory(
  product: string,
  operation: string,
  delta: number,
) {
  const target = uuid(product);
  const operationId = uuid(operation);
  if (
    !target ||
    !operationId ||
    !Number.isInteger(delta) ||
    delta === 0 ||
    Math.abs(delta) > limit
  )
    return { status: "invalid" } as const;
  const access = await operator();
  if (!access?.roles.has("catalog-admin")) return { status: "denied" } as const;
  const response = await request(
    access,
    "catalog-admin",
    "catalog",
    `/v1/admin/products/${target}/stock-adjustments`,
    "POST",
    {
      operation_id: operationId,
      delta,
    },
  );
  if (!response?.ok) return { status: outcome(response) };
  const committed = await data(
    response,
    z.object({ operation_id: z.uuid(), stock: z.number().int().nonnegative() }),
  );
  if (committed?.operation_id !== operationId)
    return { status: "unconfirmed" } as const;
  revalidatePath("/admin");
  revalidatePath(`/products/${target}`);
  return { status: "ok", stock: committed.stock } as const;
}
