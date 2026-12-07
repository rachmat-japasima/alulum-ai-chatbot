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
