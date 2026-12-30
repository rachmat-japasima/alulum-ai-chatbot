export type TotpSetup = {
  secret: string;
  issuer: string;
  account: string;
  digits: number;
  period: number;
};

const BASE32 = /^[A-Z2-7]+=*$/u;

/**
 * Parse the setup URI returned by Better Auth into display-safe setup values.
 * The raw URI is only carried into the local QR encoder, never logged.
 */
export function parseTotpSetup(totpURI: string): TotpSetup | null {
  let url: URL;
  try {
    url = new URL(totpURI.trim());
  } catch {
    return null;
  }
  if (url.protocol !== "otpauth:" || url.hostname.toLowerCase() !== "totp") {
    return null;
  }
  const secret = (url.searchParams.get("secret") ?? "")
    .replace(/\s+/gu, "")
    .toUpperCase();
  if (!secret || !BASE32.test(secret)) return null;
  const label = decodeURIComponent(url.pathname.replace(/^\/+/u, ""));
  const labelParts = label.split(":").map((part) => part.trim());
  const issuer = (url.searchParams.get("issuer") ?? labelParts[0] ?? "Al-Ulum").trim();
  const account = (labelParts.length > 1 ? labelParts.slice(1).join(":") : label).trim();
  const digits = Number(url.searchParams.get("digits") ?? 6);
  const period = Number(url.searchParams.get("period") ?? 30);
  return {
    secret,
    issuer: issuer || "Al-Ulum",
    account,
    digits: digits === 8 ? 8 : 6,
    period: Number.isFinite(period) && period > 0 ? period : 30,
  };
}

/** Show the setup key in readable groups while keeping the original value. */
export function formatSetupKey(secret: string): string {
  return secret.replace(/(.{4})/gu, "$1 ").trim();
}
