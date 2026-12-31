import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { canManageOptionalMfa, rolesRequireMfa } from "../auth/mfa-policy.ts";
import {
  enrollmentCopy,
  mfaDisableErrorView,
  mfaStatusView,
  validateMfaDisableInput,
  MFA_DISABLE_SUCCESS_MESSAGE,
  MFA_OPTIONAL_SKIP_LABEL,
  MFA_STATUS_ACTIVE,
  MFA_STATUS_ACTIVE_REQUIRED,
  MFA_STATUS_NOT_ENROLLED,
} from "../../features/auth/mfa-policy-ui.ts";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));

async function source(path: string): Promise<string> {
  return readFile(join(webRoot, path), "utf8");
}

test("profile MFA status follows Forge role policy", () => {
  for (const roleKey of ["super_admin", "administrator"]) {
    const roles = [{ role_key: roleKey }];
    const view = mfaStatusView({
      mfaEnabled: true,
      mfaRequired: rolesRequireMfa(roles),
      canManageOptionalMfa: canManageOptionalMfa(roles),
    });
    assert.equal(view.label, MFA_STATUS_ACTIVE_REQUIRED);
    assert.equal(view.canDisable, false);
    assert.equal(view.canEnroll, false);
  }

  const staffRoles = [{ role_key: "authorized_staff" }];
  const staffView = mfaStatusView({
    mfaEnabled: true,
    mfaRequired: rolesRequireMfa(staffRoles),
    canManageOptionalMfa: canManageOptionalMfa(staffRoles),
  });
  assert.equal(staffView.label, MFA_STATUS_ACTIVE);
  assert.equal(staffView.canDisable, true);
  assert.equal(staffView.canEnroll, false);

  const mixedRoles = [
    { role_key: "authorized_staff" },
    { role_key: "administrator" },
  ];
  const mixedView = mfaStatusView({
    mfaEnabled: true,
    mfaRequired: rolesRequireMfa(mixedRoles),
    canManageOptionalMfa: canManageOptionalMfa(mixedRoles),
  });
  assert.equal(mixedView.label, MFA_STATUS_ACTIVE_REQUIRED);
  assert.equal(mixedView.canDisable, false);

  const notEnrolled = mfaStatusView({
    mfaEnabled: false,
    mfaRequired: false,
    canManageOptionalMfa: true,
  });
  assert.equal(notEnrolled.label, MFA_STATUS_NOT_ENROLLED);
  assert.equal(notEnrolled.canDisable, false);
  assert.equal(notEnrolled.canEnroll, true);
});

test("role-aware enrollment copy never claims universal mandatory MFA", () => {
  const required = enrollmentCopy("required");
  assert.match(required, /Super Admin dan Administrator/u);
  const optional = enrollmentCopy("optional");
  assert.match(optional, /opsional/u);
  assert.match(optional, /halaman Profil/u);
  for (const copy of [required, optional, enrollmentCopy("unknown")]) {
    assert.equal(/MFA wajib untuk semua/iu.test(copy), false);
  }
});

test("disable form validation requires password, method, and code", () => {
  assert.deepEqual(
    validateMfaDisableInput({
      current_password: "",
      method: "totp",
      code: "123456",
    }),
    { field: "current_password", message: "Kata sandi saat ini wajib diisi." },
  );
  assert.deepEqual(
    validateMfaDisableInput({
      current_password: "secret",
      method: "sms",
      code: "123456",
    }),
    { field: "method", message: "Pilih metode verifikasi MFA." },
  );
  assert.deepEqual(
    validateMfaDisableInput({
      current_password: "secret",
      method: "totp",
      code: "   ",
    }),
    { field: "code", message: "Kode authenticator wajib diisi." },
  );
  assert.deepEqual(
    validateMfaDisableInput({
      current_password: "secret",
      method: "backup_code",
      code: "",
    }),
    { field: "code", message: "Kode pemulihan wajib diisi." },
  );
  assert.equal(
    validateMfaDisableInput({
      current_password: "secret",
      method: "totp",
      code: " 123456 ",
    }),
    null,
  );
  assert.equal(
    validateMfaDisableInput({
      current_password: "secret",
      method: "backup_code",
      code: "ABCD-EFGH",
    }),
    null,
  );
});

test("every documented disable error maps to message and focus behavior", () => {
  const cases: Array<{
    code: string;
    focus: string;
    pattern: RegExp;
    hideForm?: boolean;
    refreshState?: boolean;
    redirectToLogin?: boolean;
  }> = [
    { code: "INVALID_REQUEST", focus: "form", pattern: /Permintaan tidak valid/u },
    {
      code: "UNAUTHENTICATED",
      focus: "login",
      pattern: /masuk kembali/u,
      redirectToLogin: true,
    },
    {
      code: "CURRENT_PASSWORD_INVALID",
      focus: "current_password",
      pattern: /Kata sandi saat ini tidak valid/u,
    },
    {
      code: "INVALID_MFA_CODE",
      focus: "code",
      pattern: /Kode MFA tidak valid/u,
    },
    { code: "ORIGIN_FORBIDDEN", focus: "form", pattern: /asal permintaan/u },
    {
      code: "MFA_REQUIRED_BY_ROLE",
      focus: "role",
      pattern: /wajib untuk peran Anda/u,
      hideForm: true,
    },
    {
      code: "MFA_NOT_ENABLED",
      focus: "form",
      pattern: /sudah dalam keadaan nonaktif/u,
      refreshState: true,
    },
    {
      code: "RATE_LIMITED",
      focus: "form",
      pattern: /Tunggu 15 menit/u,
    },
    {
      code: "RATE_LIMIT_UNAVAILABLE",
      focus: "form",
      pattern: /pembatasan percobaan/u,
    },
    {
      code: "AUDIT_UNAVAILABLE",
      focus: "form",
      pattern: /audit keamanan/u,
    },
    {
      code: "MFA_DISABLE_UNAVAILABLE",
      focus: "form",
      pattern: /penonaktifan MFA/u,
    },
    {
      code: "AUTH_OUTCOME_UNKNOWN",
      focus: "form",
      pattern: /tidak diketahui/u,
      refreshState: true,
    },
  ];
  for (const item of cases) {
    const view = mfaDisableErrorView(item.code);
    assert.equal(view.focus, item.focus, item.code);
    assert.match(view.message, item.pattern, item.code);
    assert.equal(view.hideForm, item.hideForm ?? false, item.code);
    assert.equal(view.refreshState, item.refreshState ?? false, item.code);
    assert.equal(
      view.redirectToLogin,
      item.redirectToLogin ?? false,
      item.code,
    );
  }
  const unknown = mfaDisableErrorView("SOMETHING_ELSE");
  assert.equal(unknown.focus, "form");
  assert.equal(unknown.hideForm, false);
  assert.equal(unknown.redirectToLogin, false);
  assert.equal(unknown.message.length > 0, true);
});

test("disable form never marks MFA disabled before the response", async () => {
  const form = await source("features/auth/mfa-disable-form.tsx");
  const postIndex = form.indexOf("postAuth<");
  const successIndex = form.indexOf("onSuccess(MFA_DISABLE_SUCCESS_MESSAGE)");
  assert.ok(postIndex > 0);
  assert.ok(successIndex > postIndex, "success must follow the awaited response");
  assert.match(form, /\/api\/auth\/mfa\/disable/u);
  assert.match(form, /current_password/u);
  assert.match(form, /name="method"/u);
  assert.match(form, /value="totp"/u);
  assert.match(form, /value="backup_code"/u);
  assert.match(form, /name="code"/u);
  assert.match(form, /autoComplete="current-password"/u);
  assert.match(form, /autoComplete="one-time-code"/u);
  assert.match(form, /aria-live="assertive"/u);
  assert.match(form, /role="alert"/u);
  assert.match(form, /aria-expanded=\{false\}/u);
  assert.match(form, /className="h-11"/u);
  assert.match(form, /min-h-11/u);
  assert.match(form, /router\.refresh\(\)/u);
  assert.match(form, /router\.push\("\/login"\)/u);
  assert.match(form, /result\.data\?\.mfa_disabled !== true/u);
  assert.equal(form.includes("MFA_DISABLE_SUCCESS_MESSAGE ="), false);
});

test("profile section renders role status, success live region, and hides form on role error", async () => {
  const section = await source("features/auth/profile-mfa-section.tsx");
  assert.match(section, /mfaStatusView/u);
  assert.match(section, /MfaDisableForm/u);
  assert.match(section, /role="status"/u);
  assert.match(section, /aria-live="polite"/u);
  assert.match(section, /roleBlockedMessage/u);
  assert.match(section, /showDisableForm/u);
  assert.ok(MFA_DISABLE_SUCCESS_MESSAGE.includes("sesi lain"));
  assert.ok(MFA_DISABLE_SUCCESS_MESSAGE.includes("email keamanan"));
});

test("onboarding UI exposes optional skip but mandatory roles have no skip", async () => {
  const mfaSetup = await source("app/login/mfa-setup/page.tsx");
  const mfaForm = await source("features/auth/mfa-form.tsx");
  const invitation = await source("app/accept-invitation/page.tsx");
  const invitationForm = await source(
    "features/auth/invitation-onboarding-form.tsx",
  );

  assert.match(mfaSetup, /getApplicationSessionState/u);
  assert.match(mfaSetup, /rolesRequireMfa/u);
  assert.match(mfaSetup, /optionalOnboarding=\{onboarding === "1"\}/u);
  assert.match(mfaSetup, /roleHint=\{roleHint\}/u);
  assert.doesNotMatch(mfaSetup, /MFA wajib untuk semua/iu);

  assert.match(mfaForm, /MFA_OPTIONAL_SKIP_LABEL/u);
  assert.match(mfaForm, /\/api\/auth\/onboarding\/complete/u);
  assert.match(mfaForm, /body: "\{\}"/u);
  assert.match(mfaForm, /MFA_REQUIRED/u);
  assert.match(mfaForm, /skipUnavailable/u);
  assert.match(
    mfaForm,
    /onboarding && optionalOnboarding && effectiveRoleHint === "optional"/u,
  );
  assert.match(mfaForm, /className="h-11 w-full"/u);
  assert.equal(MFA_OPTIONAL_SKIP_LABEL, "Lewati untuk sekarang");
  assert.equal(mfaForm.includes("console."), false);

  assert.match(invitation, /Super Admin\s+dan Administrator/u);
  assert.match(invitation, /staf terotorisasi/u);
  assert.doesNotMatch(invitation, /MFA wajib untuk semua/iu);
  assert.match(invitationForm, /MFA_REQUIRED/u);
  assert.match(invitationForm, /\/login\/mfa-setup\?onboarding=1/u);
  assert.doesNotMatch(invitationForm, /MFA wajib untuk semua/iu);
});

test("profile page wires Forge role helpers into UI-only presentation", async () => {
  const page = await source("app/(dashboard)/profile/page.tsx");
  const section = await source("features/auth/profile-mfa-section.tsx");
  assert.match(page, /rolesRequireMfa/u);
  assert.match(page, /canManageOptionalMfa/u);
  assert.match(page, /ProfileMfaSection/u);
  assert.match(page, /mfaEnabled/u);
  assert.match(page, /MfaForm mode="enroll" redirectTo="\/profile"/u);
  assert.match(page, /roleHint=\{mfaRequired \? "required" : "optional"\}/u);
  assert.match(section, /MFA_DISABLE|mfaStatusView/u);
  assert.equal(page.includes("MFA wajib untuk semua"), false);
});

test("touch targets for new auth policy controls are at least 44px", async () => {
  const form = await source("features/auth/mfa-disable-form.tsx");
  const mfaForm = await source("features/auth/mfa-form.tsx");
  assert.match(form, /id="mfa-disable-current-password"[\s\S]*className="h-11"/u);
  assert.match(form, /id="mfa-disable-code"[\s\S]*className="h-11"/u);
  assert.match(form, /min-h-11 cursor-pointer/u);
  assert.match(form, /variant="destructive"[\s\S]*className="h-11 w-full sm:w-auto"/u);
  assert.match(form, /className="h-11"[\s\S]*aria-expanded=\{false\}/u);
  assert.match(mfaForm, /MFA_OPTIONAL_SKIP_LABEL[\s\S]*className="h-11 w-full"/u);
});
