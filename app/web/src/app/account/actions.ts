"use server";

import { revalidatePath } from "next/cache";
import { z } from "zod";
import { accountClient, addressSchema, profileSchema } from "./identity";

function result(response: Response | null) {
  if (!response?.ok) return { ok: false };
  revalidatePath("/account");
  return { ok: true };
}

export async function saveProfile(form: FormData) {
  const request = await accountClient();
  const profile = profileSchema.safeParse(Object.fromEntries(form));
  if (!profile.success || !profile.data.displayName.trim())
    return { ok: false };
  return result(await request("", "PUT", profile.data));
}

export async function saveAddress(form: FormData) {
  const request = await accountClient();
  const address = addressSchema.safeParse(Object.fromEntries(form));
  if (!address.success) return { ok: false };
  if (!form.has("id"))
    return result(await request("/addresses", "POST", address.data));
  const id = z.uuid().safeParse(form.get("id"));
  if (!id.success) return { ok: false };
  return result(await request(`/addresses/${id.data}`, "PUT", address.data));
}

export async function deleteAddress(form: FormData) {
  const request = await accountClient();
  const id = z.uuid().safeParse(form.get("id"));
  if (!id.success) return { ok: false };
  return result(await request(`/addresses/${id.data}`, "DELETE"));
}
