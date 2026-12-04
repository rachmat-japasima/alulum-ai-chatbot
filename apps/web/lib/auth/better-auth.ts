import { betterAuth } from "better-auth";
import { nextCookies } from "better-auth/next-js";
import { admin, jwt, twoFactor } from "better-auth/plugins";
import { PostgresDialect } from "kysely";
import { Pool } from "pg";

export const SESSION_IDLE_SECONDS = 30 * 60;
export const SESSION_ABSOLUTE_SECONDS = 12 * 60 * 60;
export const JWT_MAX_LIFETIME_SECONDS = 60;
export const YAYASAN_AL_ULUM_ORGANIZATION_ID =
  "10000000-0000-0000-0000-000000000001";

export type AppAuthEnvironment = {
  BETTER_AUTH_URL?: string;
  BETTER_AUTH_SECRET?: string;
  AUTH_DATABASE_URL?: string;
  AUTH_TRUSTED_ORIGINS?: string;
  AUTH_JWT_ISSUER?: string;
  AUTH_JWT_AUDIENCE?: string;
  AUTH_TRUSTED_PROXIES?: string;
  [key: string]: string | undefined;
};

export type AppAuthConfig = {
  baseURL: string;
  secret: string;
  databaseURL: string;
  trustedOrigins: string[];
  trustedProxies: string[];
  issuer: string;
  audience: string;
};

function required(value: string | undefined, name: string): string {
  const normalized = value?.trim();
  if (!normalized) throw new Error(`${name} is required`);
  return normalized;
}

export function readAppAuthConfig(
  environment: AppAuthEnvironment = process.env,
): AppAuthConfig {
  const baseURL = required(environment.BETTER_AUTH_URL, "BETTER_AUTH_URL");
  const secret = required(environment.BETTER_AUTH_SECRET, "BETTER_AUTH_SECRET");
  const databaseURL = required(environment.AUTH_DATABASE_URL, "AUTH_DATABASE_URL");
  const issuer = required(environment.AUTH_JWT_ISSUER, "AUTH_JWT_ISSUER");
  const audience = required(environment.AUTH_JWT_AUDIENCE, "AUTH_JWT_AUDIENCE");
  if (secret.length < 32) {
    throw new Error("BETTER_AUTH_SECRET must be at least 32 characters");
  }

  const base = new URL(baseURL);
  if (base.username || base.password || base.search || base.hash) {
    throw new Error("BETTER_AUTH_URL must be a clean origin URL");
  }
  if (base.pathname !== "/") {
    throw new Error("BETTER_AUTH_URL must not contain a path");
  }
  const localTestOrigin =
    environment.AUTH_E2E_ALLOW_INSECURE_HTTP === "true" &&
    (base.hostname === "localhost" || base.hostname === "host.docker.internal");
  if (environment.NODE_ENV === "production" && base.protocol !== "https:" && !localTestOrigin) {
    throw new Error("BETTER_AUTH_URL must use HTTPS in production");
  }

  const trustedOrigins = Array.from(
    new Set(
      [baseURL, ...(environment.AUTH_TRUSTED_ORIGINS ?? "").split(",")]
        .map((origin) => origin.trim().replace(/\/+$/u, ""))
        .filter(Boolean),
    ),
  );
  for (const origin of trustedOrigins) {
    const parsed = new URL(origin);
    if (parsed.pathname !== "/" || parsed.search || parsed.hash || parsed.username || parsed.password) {
      throw new Error("AUTH_TRUSTED_ORIGINS entries must be exact origins");
    }
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
      throw new Error("AUTH_TRUSTED_ORIGINS entries must use HTTP or HTTPS");
    }
    if (environment.NODE_ENV === "production" && parsed.protocol !== "https:" && !localTestOrigin) {
      throw new Error("AUTH_TRUSTED_ORIGINS entries must use HTTPS in production");
    }
    if (origin === "*") throw new Error("AUTH_TRUSTED_ORIGINS cannot contain a wildcard");
  }
  const trustedProxies = (environment.AUTH_TRUSTED_PROXIES ?? "127.0.0.1,::1")
    .split(",")
    .map((proxy) => proxy.trim())
    .filter(Boolean);

  return {
    baseURL,
    secret,
    databaseURL,
    trustedOrigins,
    trustedProxies,
    issuer,
    audience,
  };
}

export function createAppAuth(config: AppAuthConfig) {
  const pool = new Pool({
    connectionString: config.databaseURL,
    max: 10,
  });
  const auth = betterAuth({
    appName: "Al-Ulum",
    baseURL: config.baseURL,
    secret: config.secret,
    trustedOrigins: config.trustedOrigins,
    database: {
      dialect: new PostgresDialect({ pool }),
      type: "postgres",
      schemaName: "auth",
    },
    emailAndPassword: {
      enabled: true,
      disableSignUp: true,
      requireEmailVerification: true,
      minPasswordLength: 12,
      maxPasswordLength: 128,
      revokeSessionsOnPasswordReset: true,
    },
    session: {
      expiresIn: SESSION_ABSOLUTE_SECONDS,
      disableSessionRefresh: true,
      cookieCache: { enabled: false },
      additionalFields: {
        lastActivityAt: {
          type: "date",
          required: false,
          input: true,
          returned: true,
        },
      },
    },
    advanced: {
      useSecureCookies: true,
      cookiePrefix: "alulum",
      disableCSRFCheck: false,
      disableOriginCheck: false,
      ipAddress: {
        ipAddressHeaders: ["x-forwarded-for"],
        trustedProxies: config.trustedProxies,
      },
      database: {
        generateId: "uuid",
        joins: true,
      },
    },
    rateLimit: {
      enabled: true,
      window: 60,
      max: 20,
      customRules: {
        "/sign-in/email": { window: 60, max: 10 },
        "/two-factor/verify-totp": { window: 60, max: 12 },
        "/two-factor/verify-backup-code": { window: 60, max: 12 },
      },
    },
    plugins: [
      admin({
        adminRoles: ["admin"],
        defaultRole: "user",
      }),
      twoFactor({
        issuer: "Al-Ulum",
        skipVerificationOnEnable: false,
        allowPasswordless: false,
        trustDeviceMaxAge: 0,
        twoFactorCookieMaxAge: 10 * 60,
        totpOptions: {
          issuer: "Al-Ulum",
          digits: 6,
          period: 30,
          allowPasswordless: false,
          backupCodes: {
            amount: 10,
            length: 12,
            allowPasswordless: false,
          },
        },
        accountLockout: {
          enabled: true,
          maxFailedAttempts: 5,
          durationSeconds: 900,
        },
      }),
      jwt({
        disableSettingJwtHeader: true,
        jwt: {
          issuer: config.issuer,
          audience: config.audience,
          expirationTime: `${JWT_MAX_LIFETIME_SECONDS}s`,
          definePayload: ({ user, session }) => ({
            sid: session.id,
            mfa: user.twoFactorEnabled === true,
          }),
        },
        jwks: {
          keyPairConfig: { alg: "EdDSA", crv: "Ed25519" },
          rotationInterval: 30 * 24 * 60 * 60,
          gracePeriod: 60 * 60,
        },
      }),
      nextCookies(),
    ],
    disabledPaths: [
      "/token",
      "/sign-up/email",
      "/sign-in/magic-link",
      "/sign-in/social",
      "/magic-link/verify",
      "/change-email",
      "/update-session",
      "/get-session",
      "/list-sessions",
      "/revoke-session",
      "/revoke-sessions",
      "/revoke-other-sessions",
      "/delete-user",
      "/delete-user/callback",
    ],
  });

  return { auth, pool };
}

export type AppAuth = ReturnType<typeof createAppAuth>["auth"];
