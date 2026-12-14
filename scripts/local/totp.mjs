import { createHmac } from "node:crypto";
import { readFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

function decodeBase32(value) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0;
  let accumulator = 0;
  const output = [];

  for (const character of value.replace(/=+$/u, "").toUpperCase()) {
    const index = alphabet.indexOf(character);
    if (index < 0) throw new Error("invalid base32 TOTP secret");
    accumulator = (accumulator << 5) | index;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      output.push((accumulator >> bits) & 0xff);
    }
  }

  return Buffer.from(output);
}

export function generateTotp(secret, now = Date.now(), period = 30, digits = 6) {
  const counter = Math.floor(now / 1000 / period);
  const message = Buffer.alloc(8);
  message.writeBigUInt64BE(BigInt(counter));
  const digest = createHmac("sha1", decodeBase32(secret)).update(message).digest();
  const offset = digest[digest.length - 1] & 0x0f;
  const binary = digest.readUInt32BE(offset) & 0x7fffffff;
  return String(binary % 10 ** digits).padStart(digits, "0");
}

function main() {
  const path = process.argv[2];
  if (!path) {
    process.stderr.write("usage: totp.mjs <enrollment-json>\n");
    process.exit(2);
  }
  try {
    const enrollment = JSON.parse(readFileSync(path, "utf8"));
    const totpURI = typeof enrollment?.totpURI === "string" ? enrollment.totpURI : "";
    const url = new URL(totpURI);
    if (url.protocol !== "otpauth:" || url.hostname !== "totp") throw new Error("invalid URI");
    const secret = url.searchParams.get("secret") ?? "";
    const period = Number(url.searchParams.get("period") ?? 30);
    const digits = Number(url.searchParams.get("digits") ?? 6);
    if (
      !secret ||
      !Number.isInteger(period) ||
      period <= 0 ||
      !Number.isInteger(digits) ||
      digits < 6 ||
      digits > 8
    ) {
      throw new Error("invalid TOTP parameters");
    }
    process.stdout.write(generateTotp(secret, Date.now(), period, digits));
  } catch {
    process.stderr.write("invalid TOTP enrollment response\n");
    process.exit(1);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
