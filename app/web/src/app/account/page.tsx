import type { z } from "zod";
import { Input } from "@/components/ui/input";
import { displayCurrencies } from "@/lib/display-currency";
import { AccountForm } from "./account-form";
import { deleteAddress, saveAddress, saveProfile } from "./actions";
import { accountClient, listSchema, profileSchema } from "./identity";

const fields = [
  ["recipient", "Recipient", 100, true],
  ["line1", "Street address", 160, true],
  ["line2", "Apartment or unit (optional)", 160, false],
  ["city", "City", 100, true],
  ["region", "State or region (optional)", 100, false],
  ["postalCode", "Postal code (optional)", 24, false],
  ["country", "Country code (e.g. VN)", 2, true],
] as const;

function AddressForm({
  address,
}: {
  address?: z.infer<typeof listSchema>["addresses"][number];
}) {
  return (
    <AccountForm
      action={saveAddress}
      label={address ? "Save address" : "Add address"}
      reset={!address}
    >
      {address && <input type="hidden" name="id" value={address.id} />}
      {fields.map(([name, label, max, required]) => (
        <label
          htmlFor={`${address?.id ?? "new"}-${name}`}
          key={name}
          className="space-y-1 text-sm font-medium"
        >
          {label}
          <Input
            id={`${address?.id ?? "new"}-${name}`}
            name={name}
            defaultValue={address?.[name] ?? ""}
            required={required}
            maxLength={max}
            pattern={name === "country" ? "[a-zA-Z]{2}" : undefined}
          />
        </label>
      ))}
    </AccountForm>
  );
}

export default async function AccountPage() {
  const request = await accountClient();
  const [profileRes, listRes] = await Promise.all([
    request(""),
    request("/addresses"),
  ]);
  const profile = profileSchema.safeParse(
    profileRes?.ok ? await profileRes.json().catch(() => null) : null,
  );
  const list = listSchema.safeParse(
    listRes?.ok ? await listRes.json().catch(() => null) : null,
  );
  return (
    <main className="mx-auto w-full max-w-3xl space-y-8 px-4 py-8">
      <h1 className="text-3xl font-bold">My account</h1>
      <section className="space-y-4">
        <h2 className="text-xl font-semibold">Profile</h2>
        {profile.success ? (
          <AccountForm action={saveProfile} label="Save profile">
            <label
              htmlFor="displayName"
              className="space-y-1 text-sm font-medium"
            >
              Display name
              <Input
                id="displayName"
                name="displayName"
                required
                maxLength={100}
                defaultValue={profile.data.displayName}
                autoComplete="name"
              />
            </label>
            <label htmlFor="locale" className="space-y-1 text-sm font-medium">
              Locale (e.g. en or vi-VN)
              <Input
                id="locale"
                name="locale"
                required
                maxLength={6}
                pattern="[a-z]{2,3}(-[A-Z]{2})?"
                defaultValue={profile.data.locale}
              />
            </label>
            <label
              htmlFor="displayCurrency"
              className="space-y-1 text-sm font-medium"
            >
              Preferred display currency
              <select
                id="displayCurrency"
                name="displayCurrency"
                defaultValue={profile.data.displayCurrency}
                className="block w-full rounded-lg border bg-background p-2"
              >
                <option value="">Use order currency</option>
                {displayCurrencies.map((currency) => (
                  <option key={currency} value={currency}>
                    {currency}
                  </option>
                ))}
              </select>
            </label>
          </AccountForm>
        ) : (
          <p role="alert">Your profile is unavailable. Refresh to try again.</p>
        )}
      </section>
      <section className="space-y-4 border-t pt-6">
        <h2 className="text-xl font-semibold">Saved addresses</h2>
        {!list.success ? (
          <p role="alert">
            Your addresses are unavailable. Refresh to try again.
          </p>
        ) : (
          <>
            {list.data.addresses.length === 0 && (
              <p className="text-sm text-muted-foreground">
                No addresses saved yet.
              </p>
            )}
            {list.data.addresses.map((address) => (
              <details
                key={address.id}
                className="space-y-4 rounded-xl border p-4"
              >
                <summary className="cursor-pointer font-medium">
                  {address.recipient} · {address.line1}, {address.city}
                </summary>
                <AddressForm address={address} />
                <details className="space-y-2">
                  <summary className="cursor-pointer text-sm text-destructive">
                    Remove address
                  </summary>
                  <AccountForm
                    action={deleteAddress}
                    label="Confirm removal"
                    destructive
                  >
                    <input type="hidden" name="id" value={address.id} />
                  </AccountForm>
                </details>
              </details>
            ))}
            <h3 className="font-medium">New address</h3>
            <AddressForm />
          </>
        )}
      </section>
    </main>
  );
}
