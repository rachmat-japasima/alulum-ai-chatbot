import { appendFile, mkdir } from "node:fs/promises";
import { dirname } from "node:path";

type SecurityEmail = {
  to: string;
  subject: string;
  text: string;
  category: string;
};

type EmailEnvironment = {
  NODE_ENV?: string;
  AUTH_EMAIL_WEBHOOK_URL?: string;
  AUTH_EMAIL_WEBHOOK_SECRET?: string;
  AUTH_EMAIL_FROM?: string;
  AUTH_EMAIL_TEST_CAPTURE_PATH?: string;
  AUTH_E2E_TEST_MODE?: string;
};

export function validateEmailConfiguration(
  environment:
    | EmailEnvironment
    | Record<string, string | undefined> = process.env,
): void {
  if (environment.NODE_ENV !== "production") return;
  if (
    environment.AUTH_E2E_TEST_MODE === "true" &&
    environment.AUTH_EMAIL_TEST_CAPTURE_PATH
  ) {
    return;
  }
  const configuredURL = environment.AUTH_EMAIL_WEBHOOK_URL;
  let url: URL | null = null;
  try {
    url = configuredURL ? new URL(configuredURL) : null;
  } catch {
    url = null;
  }
  if (!url || url.protocol !== "https:" || !url.host) {
    throw new Error(
      "AUTH_EMAIL_WEBHOOK_URL must be an absolute HTTPS URL in production",
    );
  }
  if (
    !environment.AUTH_EMAIL_WEBHOOK_SECRET ||
    environment.AUTH_EMAIL_WEBHOOK_SECRET.length < 32
  ) {
    throw new Error(
      "AUTH_EMAIL_WEBHOOK_SECRET must have at least 32 characters in production",
    );
  }
  if (!environment.AUTH_EMAIL_FROM?.trim()) {
    throw new Error("AUTH_EMAIL_FROM is required in production");
  }
}

export async function sendSecurityEmail(message: SecurityEmail): Promise<void> {
  const capturePath = process.env.AUTH_EMAIL_TEST_CAPTURE_PATH;
  if (
    process.env.NODE_ENV !== "production" ||
    (process.env.AUTH_E2E_TEST_MODE === "true" && capturePath)
  ) {
    if (!capturePath)
      throw new Error(
        "AUTH_EMAIL_TEST_CAPTURE_PATH is required without a production mail transport",
      );
    await mkdir(dirname(capturePath), { recursive: true, mode: 0o700 });
    await appendFile(capturePath, `${JSON.stringify(message)}\n`, {
      encoding: "utf8",
      mode: 0o600,
    });
    return;
  }

  validateEmailConfiguration();
  const response = await fetch(process.env.AUTH_EMAIL_WEBHOOK_URL!, {
    method: "POST",
    redirect: "error",
    cache: "no-store",
    headers: {
      authorization: `Bearer ${process.env.AUTH_EMAIL_WEBHOOK_SECRET}`,
      "content-type": "application/json",
    },
    body: JSON.stringify({
      from: process.env.AUTH_EMAIL_FROM,
      to: message.to,
      subject: message.subject,
      text: message.text,
      category: message.category,
    }),
  });
  if (!response.ok)
    throw new Error(`email webhook returned HTTP ${response.status}`);
}
