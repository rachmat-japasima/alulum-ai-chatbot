"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";
import {
  PASSWORD_MAX_LENGTH,
  PASSWORD_MIN_LENGTH,
  passwordChangeSuccessMessage,
  validatePasswordChange,
} from "@/lib/auth/password-change";

function passwordErrorMessage(error: unknown): string {
  if (!(error instanceof AuthRequestError)) {
    return "Kata sandi tidak dapat diubah. Coba lagi.";
  }
  if (error.status === 401) {
    return "Sesi tidak valid. Masuk kembali untuk mengubah kata sandi.";
  }
  if (error.status === 429) {
    return "Terlalu banyak percobaan. Tunggu sebentar lalu coba lagi.";
  }
  if (error.status === 400 || error.status === 422) {
    return "Kata sandi saat ini tidak valid atau kata sandi baru tidak memenuhi kebijakan.";
  }
  return "Kata sandi tidak dapat diubah. Coba lagi.";
}

export function ChangePasswordForm() {
  const { phase, run } = useActionPhase();
  const pending = phase === "pending";
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const formData = new FormData(form);
    const input = {
      currentPassword: String(formData.get("currentPassword") ?? ""),
      newPassword: String(formData.get("newPassword") ?? ""),
      confirmation: String(formData.get("confirmation") ?? ""),
    };
    setError(null);
    setSuccess(null);
    const validation = validatePasswordChange(input);
    if (validation) {
      setError(validation);
      return;
    }
    const revokeOtherSessions = formData.get("revokeOtherSessions") === "on";
    try {
      await run(() =>
        postAuth("/api/auth/change-password", {
          currentPassword: input.currentPassword,
          newPassword: input.newPassword,
          revokeOtherSessions,
        }),
      );
      form.reset();
      const message = passwordChangeSuccessMessage(revokeOtherSessions);
      setSuccess(message);
      toast.success(message);
    } catch (caught) {
      const message = passwordErrorMessage(caught);
      setError(message);
      toast.error(message);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4" noValidate>
      <div className="space-y-1.5">
        <label htmlFor="current-password" className="text-sm font-medium">
          Kata sandi saat ini
        </label>
        <Input
          id="current-password"
          name="currentPassword"
          type="password"
          autoComplete="current-password"
          required
          disabled={pending}
        />
      </div>
      <div className="space-y-1.5">
        <label htmlFor="new-password" className="text-sm font-medium">
          Kata sandi baru
        </label>
        <Input
          id="new-password"
          name="newPassword"
          type="password"
          autoComplete="new-password"
          minLength={PASSWORD_MIN_LENGTH}
          maxLength={PASSWORD_MAX_LENGTH}
          required
          disabled={pending}
          aria-describedby="new-password-hint"
        />
        <p id="new-password-hint" className="text-xs text-muted-foreground">
          Minimal {PASSWORD_MIN_LENGTH} karakter. Gunakan kombinasi unik yang
          tidak dipakai di layanan lain.
        </p>
      </div>
      <div className="space-y-1.5">
        <label htmlFor="confirm-password" className="text-sm font-medium">
          Konfirmasi kata sandi baru
        </label>
        <Input
          id="confirm-password"
          name="confirmation"
          type="password"
          autoComplete="new-password"
          minLength={PASSWORD_MIN_LENGTH}
          maxLength={PASSWORD_MAX_LENGTH}
          required
          disabled={pending}
        />
      </div>
      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          name="revokeOtherSessions"
          defaultChecked
          disabled={pending}
          className="mt-0.5 size-4"
        />
        <span>Keluarkan sesi lain di perangkat lain setelah kata sandi diubah.</span>
      </label>
      {error ? (
        <p
          role="alert"
          className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive"
        >
          {error}
        </p>
      ) : null}
      {success ? (
        <p
          role="status"
          className="rounded-md border border-success/30 bg-success/10 px-3 py-2 text-sm text-success"
        >
          {success}
        </p>
      ) : null}
      <Button
        type="submit"
        className="h-11 w-full sm:w-auto"
        loading={pending}
        success={phase === "success"}
        loadingText="Menyimpan..."
        successText="Tersimpan"
      >
        Ubah kata sandi
      </Button>
    </form>
  );
}
