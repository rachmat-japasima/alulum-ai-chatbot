import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import { test } from "node:test";
import { getMigrations } from "better-auth/db/migration";
import {
  B0_AUDIENCE,
  B0_BASE_URL,
  B0_ISSUER,
  createB0ProofAuth,
} from "./auth.ts";
import { bootstrapInitialSuperAdmin } from "./bootstrap.ts";
import { createB0SafeAuthHandlers } from "./handler.ts";
import { generateTotp } from "./totp.ts";

type CookieJar = Map<string, string>;

type AuthResponse = {
  status: number;
  body: Record<string, unknown> | null;
  headers: Headers;
};

type ProofEvidence = {
  betterAuthVersion: string;
  baseURL: string;
  issuer: string;
  audience: string;
  trustedDevice?: {
    directRequestRejected: boolean;
    trustedDeviceCookieIssued: boolean;
    laterLoginRequiredMfa?: boolean;
  };
  [key: string]: unknown;
};

function applySetCookies(jar: CookieJar, headers: Headers): string[] {
  const cookies = headers.getSetCookie();
  for (const cookie of cookies) {
    const pair = cookie.split(";", 1)[0];
    const separator = pair.indexOf("=");
    if (separator < 0) continue;
    const name = pair.slice(0, separator);
    const value = pair.slice(separator + 1);
    if (!value || /(?:^|;\s*)max-age=0(?:;|$)/iu.test(cookie)) jar.delete(name);
    else jar.set(name, value);
  }
  return cookies;
}

function cookieHeader(jar: CookieJar): string {
  return [...jar.entries()].map(([name, value]) => `${name}=${value}`).join("; ");
}

function headersWithCookies(jar: CookieJar): Headers {
  const headers = new Headers();
  const cookie = cookieHeader(jar);
  if (cookie) headers.set("cookie", cookie);
  return headers;
}

function assertNoSessionToken(value: unknown): void {
  assert.doesNotMatch(JSON.stringify(value), /(?:^|[,{"])(?:"token"|"sessionToken")\s*:/u);
}

function decodeJwtPayload(token: string): Record<string, unknown> {
  const segment = token.split(".")[1];
  assert.ok(segment, "JWT payload segment is present");
  return JSON.parse(Buffer.from(segment, "base64url").toString("utf8")) as Record<string, unknown>;
}

test("P8.4-B0 Better Auth foundation proof", async (t) => {
  const databaseUrl = process.env.B0_DATABASE_URL;
  const authSecret = process.env.B0_AUTH_SECRET;
  const fixturePath = process.env.B0_FIXTURE_PATH;
  const evidenceDir = process.env.B0_EVIDENCE_DIR;

  assert.ok(databaseUrl, "B0_DATABASE_URL is required");
  assert.ok(authSecret && authSecret.length >= 32, "B0_AUTH_SECRET must be at least 32 characters");
  assert.ok(fixturePath, "B0_FIXTURE_PATH is required");
  assert.ok(evidenceDir, "B0_EVIDENCE_DIR is required");

  const { auth, pool } = createB0ProofAuth(databaseUrl, authSecret);
  const handlers = createB0SafeAuthHandlers(auth);
  let clientAddress = 10;
  const evidence: ProofEvidence = {
    betterAuthVersion: "1.7.29",
    baseURL: B0_BASE_URL,
    issuer: B0_ISSUER,
    audience: B0_AUDIENCE,
  };

  async function post(
    path: string,
    body: Record<string, unknown>,
    jar: CookieJar,
    trustedOrigin = true,
  ): Promise<AuthResponse> {
    const headers = new Headers({
      "content-type": "application/json",
      origin: trustedOrigin ? B0_BASE_URL : "https://evil.b0.invalid",
      "sec-fetch-site": trustedOrigin ? "same-origin" : "cross-site",
      "user-agent": "P8.4-B0-proof",
      "x-b0-client-ip": `198.51.100.${clientAddress++}`,
    });
    const cookie = cookieHeader(jar);
    if (cookie) headers.set("cookie", cookie);

    const response = await handlers.POST(
      new Request(`${B0_BASE_URL}${path}`, {
        method: "POST",
        headers,
        body: JSON.stringify(body),
      }),
    );
    const responseBody = await response.json().catch(() => null) as Record<string, unknown> | null;
    const setCookies = applySetCookies(jar, response.headers);
    assert.equal(response.headers.get("set-auth-jwt"), null);
    assertNoSessionToken(responseBody);
    evidence.lastBrowserResponse = {
      path,
      status: response.status,
      setCookieCount: setCookies.length,
      tokenFieldsPresent: false,
      setAuthJwtPresent: false,
    };
    return { status: response.status, body: responseBody, headers: response.headers };
  }

  t.after(async () => {
    await pool.end();
  });

  await pool.query(`
    CREATE TABLE public.b0_bootstrap_state (
      id smallint PRIMARY KEY CHECK (id = 1),
      auth_user_id uuid NOT NULL UNIQUE,
      completed_at timestamptz NOT NULL DEFAULT now()
    )
  `);
  await pool.query(`
    CREATE TABLE public.b0_application_users (
      id uuid PRIMARY KEY,
      auth_user_id uuid NOT NULL UNIQUE,
      email varchar(320) NOT NULL,
      status varchar(20) NOT NULL CHECK (status IN ('active', 'inactive')),
      created_at timestamptz NOT NULL DEFAULT now()
    )
  `);

  const migrations = await getMigrations(auth.options);
  await migrations.runMigrations();
  evidence.authMigrationsApplied = true;

  await t.test("PostgreSQL persistence and public signup denial", async () => {
    const tables = await pool.query<{ table_name: string }>(
      `SELECT table_name FROM information_schema.tables WHERE table_schema = 'auth' ORDER BY table_name`,
    );
    assert.deepEqual(
      tables.rows.map((row) => row.table_name),
      ["account", "jwks", "session", "twoFactor", "user", "verification"],
    );

    const jar: CookieJar = new Map();
    const publicSignup = await post("/api/auth/sign-up/email", {
      email: "public-signup@b0.invalid",
      password: "public-signup-password",
      name: "Public Signup",
    }, jar);
    assert.equal(publicSignup.status, 404);

    await assert.rejects(
      auth.api.signUpEmail({
        body: {
          email: "direct-signup@b0.invalid",
          password: "direct-signup-password",
          name: "Direct Signup",
        },
      }),
      /sign up is not enabled/i,
    );
    const count = await pool.query<{ count: number }>("SELECT count(*)::int AS count FROM auth.\"user\"");
    assert.equal(count.rows[0]?.count, 0);
    evidence.publicSignupDenied = true;
    evidence.postgresAuthTablesPersisted = true;
  });

  const adminEmail = "super-admin@b0.invalid";
  const adminPassword = "B0-foundation-password-42";
  let applicationUserId = "";
  let authUserId = "";

  await t.test("one-time Super Admin bootstrap", async () => {
    const expectedToken = "b0-bootstrap-token-0123456789abcdef";
    const wrongToken = "b0-bootstrap-token-fedcba9876543210";
    const consoleLog = t.mock.method(console, "log");
    const consoleWarn = t.mock.method(console, "warn");
    const consoleError = t.mock.method(console, "error");

    await assert.rejects(
      bootstrapInitialSuperAdmin({
        auth,
        pool,
        suppliedToken: wrongToken,
        expectedToken,
        email: adminEmail,
        password: adminPassword,
        displayName: "B0 Super Admin",
      }),
      (error: unknown) => {
        assert.equal((error as { code?: string }).code, "BOOTSTRAP_FORBIDDEN");
        assert.doesNotMatch(String(error), new RegExp(wrongToken, "u"));
        return true;
      },
    );

    const created = await bootstrapInitialSuperAdmin({
      auth,
      pool,
      suppliedToken: expectedToken,
      expectedToken,
      email: adminEmail,
      password: adminPassword,
      displayName: "B0 Super Admin",
    });
    applicationUserId = created.applicationUserId;
    authUserId = created.authUserId;
    const persistedUser = await pool.query<{ id: string }>(
      `SELECT id FROM auth."user" WHERE email = $1`,
      [adminEmail],
    );
    assert.equal(authUserId, persistedUser.rows[0]?.id);

    await assert.rejects(
      bootstrapInitialSuperAdmin({
        auth,
        pool,
        suppliedToken: expectedToken,
        expectedToken,
        email: "second-super-admin@b0.invalid",
        password: adminPassword,
        displayName: "Second Super Admin",
      }),
      (error: unknown) => (error as { code?: string }).code === "BOOTSTRAP_ALREADY_COMPLETED",
    );

    const state = await pool.query<{ auth_user_id: string }>(
      "SELECT auth_user_id FROM public.b0_bootstrap_state WHERE id = 1",
    );
    assert.equal(state.rows[0]?.auth_user_id, authUserId);
    assert.equal(JSON.stringify(state.rows).includes(expectedToken), false);
    const loggedValues = [consoleLog, consoleWarn, consoleError]
      .flatMap((mock) => mock.mock.calls)
      .flatMap((call) => call.arguments)
      .map(String)
      .join("\n");
    assert.equal(loggedValues.includes(expectedToken) || loggedValues.includes(wrongToken), false);

    await assert.rejects(
      pool.query(
        `INSERT INTO public.b0_application_users (id, auth_user_id, email, status)
         VALUES ($1, $2, $3, 'active')`,
        [randomUUID(), authUserId, "duplicate@b0.invalid"],
      ),
      /duplicate key value violates unique constraint/u,
    );
    const adminRoute = await post("/api/auth/admin/create-user", {
      email: "route-user@b0.invalid",
      name: "Route User",
    }, new Map());
    assert.equal(adminRoute.status, 404);
    evidence.bootstrap = {
      unauthorizedAttemptRejected: true,
      repeatRejected: true,
      tokenPersisted: false,
      tokenExposedInError: false,
      tokenExposedInLogs: false,
      publicAdminCreationRouteDenied: true,
      uniqueAuthSubjectMapping: true,
    };
  });

  const jar: CookieJar = new Map();
  let currentSessionCopies = "";
  let jwtSessionCookie = "";
  let jwtFixtureBody: Record<string, unknown> | null = null;

  await t.test("secure session persistence, CSRF, and logout", async () => {
    const csrfDenied = await post("/api/auth/sign-in/email", {
      email: adminEmail,
      password: adminPassword,
    }, jar, false);
    assert.equal(csrfDenied.status, 403);

    const login = await post("/api/auth/sign-in/email", {
      email: adminEmail,
      password: adminPassword,
    }, jar);
    assert.equal(login.status, 200);
    assert.equal("token" in (login.body ?? {}), false);

    const sessionSetCookies = login.headers.getSetCookie().filter((cookie) => cookie.includes("session_token"));
    assert.ok(sessionSetCookies.length > 0, "session cookie is set");
    for (const cookie of sessionSetCookies) {
      assert.match(cookie, /;\s*HttpOnly(?:;|$)/iu);
      assert.match(cookie, /;\s*Secure(?:;|$)/iu);
      assert.match(cookie, /;\s*SameSite=Lax(?:;|$)/iu);
      assert.match(cookie, /;\s*Path=\/(?:;|$)/iu);
      assert.doesNotMatch(cookie, /;\s*Domain=/iu);
    }

    const authoritativeSession = await auth.api.getSession({ headers: headersWithCookies(jar) });
    assert.equal(authoritativeSession?.user.id, authUserId);
    const persistedSessions = await pool.query<{ count: number }>(
      `SELECT count(*)::int AS count FROM auth.session WHERE "userId" = $1`,
      [authUserId],
    );
    assert.equal(persistedSessions.rows[0]?.count, 1);
    evidence.cookies = {
      httpOnly: true,
      secure: true,
      sameSite: "Lax",
      hostOnly: true,
    };
    evidence.csrfDenied = true;
    evidence.sessionPersisted = true;
  });

  let totpSecret = "";
  let firstBackupCode = "";
  let totpPeriod = 30;
  let totpDigits = 6;

  await t.test("TOTP enrollment and one-time backup code", async () => {
    const enrollment = await post("/api/auth/two-factor/enable", {
      password: adminPassword,
      method: "totp",
    }, jar);
    assert.equal(enrollment.status, 200);
    const totpURI = String(enrollment.body?.totpURI ?? "");
    const backupCodes = enrollment.body?.backupCodes;
    assert.ok(totpURI.startsWith("otpauth://totp/"));
    assert.ok(Array.isArray(backupCodes) && backupCodes.length >= 8);
    const parsed = new URL(totpURI);
    totpSecret = parsed.searchParams.get("secret") ?? "";
    totpDigits = Number(parsed.searchParams.get("digits") ?? 6);
    totpPeriod = Number(parsed.searchParams.get("period") ?? 30);
    firstBackupCode = String(backupCodes[0]);
    assert.ok(totpSecret && firstBackupCode);

    const enrollmentVerification = await post("/api/auth/two-factor/verify-totp", {
      code: generateTotp(totpSecret, Date.now(), totpPeriod, totpDigits),
      trustDevice: false,
    }, jar);
    assert.equal(enrollmentVerification.status, 200);
    assert.equal("token" in (enrollmentVerification.body ?? {}), false);

    const backupFirstUse = await post("/api/auth/two-factor/verify-backup-code", {
      code: firstBackupCode,
    }, jar);
    assert.equal(backupFirstUse.status, 200);
    const backupReuse = await post("/api/auth/two-factor/verify-backup-code", {
      code: firstBackupCode,
    }, jar);
    assert.equal(backupReuse.status, 401);
    evidence.mfa = {
      totpEnrolled: true,
      totpVerified: true,
      backupCodeGenerated: true,
      backupCodeSingleUse: true,
    };
  });

  await t.test("trusted-device bypass is rejected and fresh login still requires MFA", async () => {
    currentSessionCopies = cookieHeader(jar);
    const logout = await post("/api/auth/sign-out", {}, jar);
    assert.equal(logout.status, 200);
    assert.equal(await auth.api.getSession({ headers: new Headers({ cookie: currentSessionCopies }) }), null);

    const passwordChallenge = await post("/api/auth/sign-in/email", {
      email: adminEmail,
      password: adminPassword,
    }, jar);
    assert.equal(passwordChallenge.status, 200);
    assert.equal(passwordChallenge.body?.twoFactorRedirect, true);

    const trustedDeviceAttempt = await post("/api/auth/two-factor/verify-totp", {
      code: generateTotp(totpSecret, Date.now(), totpPeriod, totpDigits),
      trustDevice: true,
    }, jar);
    assert.equal(trustedDeviceAttempt.status, 403);
    assert.equal(trustedDeviceAttempt.body?.error && (trustedDeviceAttempt.body.error as { code?: string }).code, "TRUSTED_DEVICE_FORBIDDEN");

    const secondFactor = await post("/api/auth/two-factor/verify-totp", {
      code: generateTotp(totpSecret, Date.now(), totpPeriod, totpDigits),
      trustDevice: false,
    }, jar);
    assert.equal(secondFactor.status, 200);
    assert.equal("token" in (secondFactor.body ?? {}), false);
    assert.equal((await auth.api.getSession({ headers: headersWithCookies(jar) }))?.user.id, authUserId);
    evidence.trustedDevice = {
      directRequestRejected: true,
      trustedDeviceCookieIssued: secondFactor.headers.getSetCookie().some((cookie) => cookie.includes("trust_device")),
    };
    assert.equal(evidence.trustedDevice.trustedDeviceCookieIssued, false);
  });

  await t.test("server-only short-lived JWT and JWKS rotation", async () => {
    const sessionHeaders = headersWithCookies(jar);
    jwtSessionCookie = cookieHeader(jar);
    const tokenBeforeRotation = (await auth.api.getToken({ headers: sessionHeaders })).token;
    const jwksBeforeRotation = await auth.api.getJwks();
    const beforeClaims = decodeJwtPayload(tokenBeforeRotation);
    assert.equal(beforeClaims.iss, B0_ISSUER);
    assert.equal(beforeClaims.aud, B0_AUDIENCE);
    assert.equal(beforeClaims.sub, authUserId);
    assert.equal(beforeClaims.mfa, true);
    assert.equal(Number(beforeClaims.exp) - Number(beforeClaims.iat), 60);
    for (const forbiddenClaim of ["role", "roles", "permissions", "organization", "organizationId", "unitIds"]) {
      assert.equal(forbiddenClaim in beforeClaims, false);
    }

    await pool.query(`UPDATE auth.jwks SET "expiresAt" = '1970-01-01T00:00:00Z'`);
    const tokenAfterRotation = (await auth.api.getToken({ headers: sessionHeaders })).token;
    const jwksAfterRotation = await auth.api.getJwks();
    const beforeJwtKid = JSON.parse(Buffer.from(tokenBeforeRotation.split(".")[0], "base64url").toString("utf8")).kid;
    const afterJwtKid = JSON.parse(Buffer.from(tokenAfterRotation.split(".")[0], "base64url").toString("utf8")).kid;
    assert.ok(beforeJwtKid);
    assert.ok(afterJwtKid);
    assert.notEqual(beforeJwtKid, afterJwtKid);

    jwtFixtureBody = {
      databaseUrl,
      issuer: B0_ISSUER,
      audience: B0_AUDIENCE,
      authUserId,
      applicationUserId,
      tokenBeforeRotation,
      tokenAfterRotation,
      jwksBeforeRotation,
      jwksAfterRotation,
    };
    evidence.jwt = {
      serverSideIssuance: true,
      issuer: B0_ISSUER,
      audience: B0_AUDIENCE,
      algorithm: "EdDSA",
      maximumLifetimeSeconds: Number(beforeClaims.exp) - Number(beforeClaims.iat),
      subjectMapped: true,
      rotationCreatedNewKid: true,
      browserReceivedJwt: false,
    };
  });

  await t.test("no trusted-device bypass after a later password login", async () => {
    const logout = await post("/api/auth/sign-out", {}, jar);
    assert.equal(logout.status, 200);
    assert.equal(await auth.api.getSession({ headers: new Headers({ cookie: jwtSessionCookie }) }), null);
    assert.ok(jwtFixtureBody);
    await writeFile(fixturePath!, JSON.stringify({
      ...jwtFixtureBody,
      sessionRevokedBeforeVerification: true,
    }), { mode: 0o600 });
    const challenge = await post("/api/auth/sign-in/email", {
      email: adminEmail,
      password: adminPassword,
    }, jar);
    assert.equal(challenge.status, 200);
    assert.equal(challenge.body?.twoFactorRedirect, true);
    assert.equal(
      challenge.headers.getSetCookie().some((cookie) => cookie.includes("trust_device")),
      false,
    );
    assert.ok(evidence.trustedDevice);
    evidence.trustedDevice.laterLoginRequiredMfa = true;
    evidence.residualRevocation = {
      sessionRevokedBeforeGoVerification: true,
      maximumResidualJwtSeconds: 60,
    };
  });

  await mkdir(evidenceDir!, { recursive: true });
  await writeFile(`${evidenceDir}/better-auth.json`, `${JSON.stringify(evidence, null, 2)}\n`, { mode: 0o600 });

  assert.equal(applicationUserId.length > 0, true);
});
