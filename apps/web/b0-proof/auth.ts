import { betterAuth } from "better-auth";
import { admin, jwt, twoFactor } from "better-auth/plugins";
import { nextCookies } from "better-auth/next-js";
import { PostgresDialect } from "kysely";
import { Pool } from "pg";

export const B0_BASE_URL = "https://app.b0.invalid";
export const B0_ISSUER = "https://app.b0.invalid";
export const B0_AUDIENCE = "alulum-go-api";

export function createB0ProofAuth(databaseUrl: string, secret: string) {
  const pool = new Pool({
    connectionString: databaseUrl,
    max: 8,
  });

  const auth = betterAuth({
    appName: "Al-Ulum B0 Proof",
    baseURL: B0_BASE_URL,
    secret,
    trustedOrigins: [B0_BASE_URL],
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
    },
    session: {
      expiresIn: 12 * 60 * 60,
      disableSessionRefresh: true,
      cookieCache: { enabled: false },
    },
    advanced: {
      useSecureCookies: true,
      cookiePrefix: "alulum-b0",
      disableCSRFCheck: false,
      disableOriginCheck: false,
      ipAddress: {
        ipAddressHeaders: ["x-b0-client-ip"],
      },
      database: {
        generateId: "uuid",
        joins: true,
      },
    },
    rateLimit: {
      enabled: true,
      window: 60,
      max: 50,
    },
    plugins: [
      admin({
        adminRoles: ["admin"],
        defaultRole: "user",
      }),
      twoFactor({
        issuer: "Al-Ulum B0",
        skipVerificationOnEnable: false,
        allowPasswordless: false,
        trustDeviceMaxAge: 0,
        accountLockout: {
          enabled: true,
          maxFailedAttempts: 5,
          durationSeconds: 300,
        },
      }),
      jwt({
        disableSettingJwtHeader: true,
        jwt: {
          issuer: B0_ISSUER,
          audience: B0_AUDIENCE,
          expirationTime: "60s",
          definePayload: ({ user, session }) => ({
            sid: session.id,
            mfa: user.twoFactorEnabled === true,
          }),
        },
        jwks: {
          keyPairConfig: { alg: "EdDSA", crv: "Ed25519" },
          rotationInterval: 60 * 60,
          gracePeriod: 1,
        },
      }),
      nextCookies(),
    ],
    disabledPaths: [
      "/token",
      "/sign-up/email",
      "/change-email",
      "/update-session",
      "/get-session",
      "/list-sessions",
      "/revoke-session",
      "/revoke-sessions",
      "/revoke-other-sessions",
      "/delete-user",
    ],
  });

  return { auth, pool };
}

export type B0ProofAuth = ReturnType<typeof createB0ProofAuth>["auth"];
