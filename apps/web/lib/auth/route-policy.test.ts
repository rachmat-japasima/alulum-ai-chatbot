import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const root = new URL("../../", import.meta.url);

test("every custom administrative mutation uses the durable audit wrapper", async () => {
  for (const path of [
    "app/api/auth/staff/invitations/route.ts",
    "app/api/auth/recovery/mfa/route.ts",
    "app/api/auth/staff/status/route.ts",
    "app/api/auth/onboarding/password/route.ts",
    "app/api/auth/onboarding/complete/route.ts",
    "app/api/auth/sessions/route.ts",
    "app/api/auth/mfa/disable/route.ts",
  ]) {
    const source = await readFile(new URL(path, root), "utf8");
    assert.match(source, /runWithSecurityAudit/u, path);
  }
});

test("sensitive audit entries use server-resolved actor context", async () => {
  for (const path of [
    "app/api/auth/[...all]/route.ts",
    "app/api/auth/staff/invitations/route.ts",
    "app/api/auth/recovery/mfa/route.ts",
    "app/api/auth/staff/status/route.ts",
    "app/api/auth/onboarding/password/route.ts",
    "app/api/auth/onboarding/complete/route.ts",
    "app/api/auth/sessions/route.ts",
    "app/api/auth/mfa/disable/route.ts",
  ]) {
    const source = await readFile(new URL(path, root), "utf8");
    assert.match(source, /resolveSecurityAuditActor\(request\)/u, path);
    assert.match(source, /\.\.\.actor/u, path);
  }

  const logoutSource = await readFile(
    new URL("app/login/actions.ts", root),
    "utf8",
  );
  assert.match(logoutSource, /securityAuditActorFromSession\(session\)/u);
  assert.match(logoutSource, /\.\.\.actor/u);
});

test("authenticated administrative helpers use the canonical idle policy", async () => {
  for (const path of [
    "lib/auth/staff-invitations.ts",
    "lib/auth/recovery.ts",
    "lib/auth/staff-status.ts",
    "lib/auth/onboarding.ts",
  ]) {
    const source = await readFile(new URL(path, root), "utf8");
    assert.match(source, /getSessionFromHeaders/u, path);
    assert.doesNotMatch(source, /api\.getSession\s*\(/u, path);
  }
});

test("logout records intent before revocation and never ignores audit failure", async () => {
  const source = await readFile(
    new URL("app/login/actions.ts", root),
    "utf8",
  );
  assert.match(source, /beginSecurityAudit\([\s\S]*signOut\(/u);
  assert.match(source, /security_audit=pending/u);
  assert.doesNotMatch(source, /recordSecurityEvent\([\s\S]*\.catch\(\(\) => undefined\)/u);
});


test("native two-factor disable stays unrouted and the custom route carries the contract", async () => {
  const allRoute = await readFile(new URL("app/api/auth/[...all]/route.ts", root), "utf8");
  assert.doesNotMatch(allRoute, /"\/api\/auth\/two-factor\/disable"/u);
  const betterAuth = await readFile(new URL("lib/auth/better-auth.ts", root), "utf8");
  assert.match(betterAuth, /"\/two-factor\/disable"/u);
  const route = await readFile(
    new URL("app/api/auth/mfa/disable/route.ts", root),
    "utf8",
  );
  for (const pattern of [
    /isTrustedBFFMutation/u,
    /getSessionFromHeaders/u,
    /resolveSecurityAuditActor\(request\)/u,
    /\.\.\.actor/u,
    /runWithSecurityAudit/u,
    /authentication\.mfa\.disabled/u,
    /enforceRateLimit\(request, "mfa_disable"/u,
    /parseMfaDisableInput/u,
    /disableOwnMfa/u,
  ]) {
    assert.match(route, pattern);
  }
  const helper = await readFile(
    new URL("lib/auth/mfa-disable.ts", root),
    "utf8",
  );
  const store = await readFile(
    new URL("lib/auth/mfa-disable-store.ts", root),
    "utf8",
  );
  assert.match(store, /DELETE FROM auth\."twoFactor"/u);
  assert.match(store, /DELETE FROM auth\.session WHERE "userId" = \$1 AND id <> \$2/u);
  assert.match(helper, /verifyPassword/u);
  assert.match(helper, /verifyTOTP/u);
  assert.match(helper, /verifyBackupCode/u);
  assert.match(helper, /category: "mfa_disabled"/u);
  assert.match(helper, /mfa_disable_email_failed/u);
  assert.match(helper, /canManageOptionalMfa/u);
});

test("optional onboarding no longer requires MFA at BFF and maps Go MFA_REQUIRED", async () => {
  const onboarding = await readFile(new URL("lib/auth/onboarding.ts", root), "utf8");
  const completeFn = onboarding.slice(onboarding.indexOf("export async function completeInvitationOnboarding"));
  assert.doesNotMatch(completeFn, /session\.user\.twoFactorEnabled/u);
  assert.match(completeFn, /MFA_REQUIRED/u);
  const route = await readFile(
    new URL("app/api/auth/onboarding/complete/route.ts", root),
    "utf8",
  );
  assert.match(route, /code === "MFA_REQUIRED"/u);
});
