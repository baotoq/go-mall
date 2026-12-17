export const displayCurrencies = [
  "USD",
  "EUR",
  "GBP",
  "CAD",
  "AUD",
  "CHF",
  "SGD",
  "JPY",
  "VND",
  "KRW",
  "KWD",
] as const;

export const localePattern = /^[a-z]{2,3}(-[A-Z]{2})?$/;

export type DisplayPreference = { currency?: string; locale?: string };

// Render minor units exactly, even for a target FX estimate above the safe
// integer range. Intl chooses the currency symbol, grouping and sign; replace
// only the fractional digits without floating-point division.
export function formatMinorAmount(
  units: number | string,
  currency: string,
  locale = "en-US",
  fractionDigits?: number,
) {
  if (!/^[A-Z]{3}$/.test(currency)) return "Price unavailable";
  const language = localePattern.test(locale) ? locale : "en-US";
  const digits =
    fractionDigits ??
    (currency === "KWD" ? 3 : ["JPY", "VND", "KRW"].includes(currency) ? 0 : 2);
  const formatter = new Intl.NumberFormat(language, {
    style: "currency",
    currency,
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
  const amount = BigInt(units);
  const zero = BigInt(0);
  const abs = amount < zero ? -amount : amount;
  const scale = BigInt(10 ** digits);
  const whole = abs / scale;
  const major = amount < zero ? (whole === zero ? -0 : -whole) : whole;
  const number = new Intl.NumberFormat(language, { useGrouping: false });
  const fraction = (abs % scale)
    .toString()
    .padStart(digits, "0")
    .split("")
    .map((digit) => number.format(Number(digit)))
    .join("");
  return formatter
    .formatToParts(major)
    .map(({ type, value }) => (type === "fraction" ? fraction : value))
    .join("");
}
