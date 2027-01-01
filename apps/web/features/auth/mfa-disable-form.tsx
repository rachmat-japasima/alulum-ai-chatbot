"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { ShieldOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";
import {
  MFA_DISABLE_ACTION_LABEL,
  MFA_DISABLE_CONFIRMATION_NOTE,
  MFA_DISABLE_SUCCESS_MESSAGE,
  MFA_REQUIRED_BY_ROLE_NOTICE,
  mfaDisableErrorView,
  validateMfaDisableInput,
  type MfaDisableErrorFocus,
  type MfaDisableMethod,
} from "./mfa-policy-ui";

export function MfaDisableForm({
  onSuccess,
  onRoleBlocked,
}: {
  onSuccess: (message: string) => void;
  onRoleBlocked: (message: string) => void;
}) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [focusTarget, setFocusTarget] = useState<MfaDisableErrorFocus | null>(
    null,
  );
  const [method, setMethod] = useState<MfaDisableMethod>("totp");
  const formRef = useRef<HTMLFormElement>(null);
  const openButtonRef = useRef<HTMLButtonElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);
  const totpRef = useRef<HTMLInputElement>(null);
  const backupCodeMethodRef = useRef<HTMLInputElement>(null);
  const codeRef = useRef<HTMLInputElement>(null);
  const errorRef = useRef<HTMLParagraphElement>(null);

  useEffect(() => {
    if (!open) {
      openButtonRef.current?.focus();
      return;
    }
    passwordRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!error || !focusTarget) return;
    if (focusTarget === "current_password") {
      passwordRef.current?.focus();
    } else if (focusTarget === "method") {
      (method === "totp" ? totpRef : backupCodeMethodRef).current?.focus();
    } else if (focusTarget === "code") {
      codeRef.current?.focus();
    } else {
      errorRef.current?.focus();
    }
  }, [error, focusTarget, method]);

  function closeForm() {
    formRef.current?.reset();
    setError(null);
    setFocusTarget(null);
    setMethod("totp");
    setOpen(false);
  }

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    setError(null);
    setFocusTarget(null);
    const formData = new FormData(event.currentTarget);
    const input = {
      current_password: String(formData.get("current_password") ?? ""),
      method: String(formData.get("method") ?? ""),
      code: String(formData.get("code") ?? ""),
    };
    const validation = validateMfaDisableInput(input);
    if (validation) {
      setError(validation.message);
      setFocusTarget(validation.field);
      return;
    }
    if (input.method !== "totp" && input.method !== "backup_code") return;

    setPending(true);
    try {
      const result = await postAuth<{
        data?: { mfa_disabled?: boolean; revoked_other_sessions?: number };
      }>("/api/auth/mfa/disable", {
        current_password: input.current_password,
        method: input.method,
        code: input.code.trim(),
      });
      if (result.data?.mfa_disabled !== true) {
        const view = mfaDisableErrorView("AUTH_OUTCOME_UNKNOWN");
        setError(view.message);
        setFocusTarget(view.focus);
        router.refresh();
        return;
      }
      onSuccess(MFA_DISABLE_SUCCESS_MESSAGE);
      router.refresh();
    } catch (caught) {
      const view = mfaDisableErrorView(
        caught instanceof AuthRequestError ? caught.code : undefined,
      );
      if (view.redirectToLogin) {
        router.push("/login");
        router.refresh();
        return;
      }
      if (view.hideForm) {
        onRoleBlocked(MFA_REQUIRED_BY_ROLE_NOTICE);
        router.refresh();
        return;
      }
      setError(view.message);
      setFocusTarget(view.focus);
      if (view.refreshState) router.refresh();
    } finally {
      setPending(false);
    }
  }

  if (!open) {
    return (
      <Button
        ref={openButtonRef}
        type="button"
        variant="outline"
        className="h-11"
        onClick={() => setOpen(true)}
        aria-expanded={false}
        aria-controls="mfa-disable-form"
      >
        <ShieldOff aria-hidden />
        {MFA_DISABLE_ACTION_LABEL}
      </Button>
    );
  }

  return (
    <form
      ref={formRef}
      id="mfa-disable-form"
      onSubmit={submit}
      className="space-y-4 rounded-lg border border-destructive/30 bg-destructive/5 p-4"
      noValidate
      aria-label="Konfirmasi nonaktifkan MFA"
    >
      <p className="text-sm text-muted-foreground">
        {MFA_DISABLE_CONFIRMATION_NOTE}
      </p>

      <div className="space-y-1.5">
        <label htmlFor="mfa-disable-current-password" className="text-sm font-medium">
          Kata sandi saat ini
        </label>
        <Input
          ref={passwordRef}
          id="mfa-disable-current-password"
          name="current_password"
          type="password"
          autoComplete="current-password"
          className="h-11"
          required
          disabled={pending}
        />
      </div>

      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">Metode verifikasi</legend>
        <div className="grid gap-2 sm:grid-cols-2">
          <label className="flex min-h-11 cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm has-[:checked]:border-primary has-[:checked]:bg-accent">
            <input
              ref={totpRef}
              type="radio"
              name="method"
              value="totp"
              checked={method === "totp"}
              onChange={() => setMethod("totp")}
              disabled={pending}
              className="size-4"
            />
            <span>Kode authenticator (TOTP)</span>
          </label>
          <label className="flex min-h-11 cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm has-[:checked]:border-primary has-[:checked]:bg-accent">
            <input
              ref={backupCodeMethodRef}
              type="radio"
              name="method"
              value="backup_code"
              checked={method === "backup_code"}
              onChange={() => setMethod("backup_code")}
              disabled={pending}
              className="size-4"
            />
            <span>Kode pemulihan</span>
          </label>
        </div>
      </fieldset>

      <div className="space-y-1.5">
        <label htmlFor="mfa-disable-code" className="text-sm font-medium">
          {method === "totp" ? "Kode authenticator" : "Kode pemulihan"}
        </label>
        <Input
          ref={codeRef}
          id="mfa-disable-code"
          name="code"
          autoComplete="one-time-code"
          inputMode={method === "totp" ? "numeric" : "text"}
          className="h-11"
          required
          disabled={pending}
        />
      </div>

      {error ? (
        <p
          ref={errorRef}
          role="alert"
          aria-live="assertive"
          tabIndex={-1}
          className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {error}
        </p>
      ) : null}

      <div className="flex flex-col gap-2 sm:flex-row">
        <Button
          type="submit"
          variant="destructive"
          className="h-11 w-full sm:w-auto"
          disabled={pending}
        >
          {pending ? "Menonaktifkan..." : "Konfirmasi nonaktifkan MFA"}
        </Button>
        <Button
          type="button"
          variant="outline"
          className="h-11 w-full sm:w-auto"
          onClick={closeForm}
          disabled={pending}
        >
          Batal
        </Button>
      </div>
    </form>
  );
}
