"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";

type MfaMode = "challenge" | "enroll";

export function MfaForm({
  mode,
  onboarding = false,
}: {
  mode: MfaMode;
  onboarding?: boolean;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState<string | null>(null);
  const [enrollment, setEnrollment] = useState<{
    totpURI: string;
    backupCodes: string[];
  } | null>(null);

  function verify(formData: FormData, backupCode = false) {
    setError(null);
    startTransition(async () => {
      try {
        await postAuth(
          backupCode
            ? "/api/auth/two-factor/verify-backup-code"
            : "/api/auth/two-factor/verify-totp",
          {
            code: String(formData.get("code") ?? "").trim(),
            trustDevice: false,
          },
        );
        if (onboarding) {
          const completion = await fetch("/api/auth/onboarding/complete", {
            method: "POST",
            credentials: "same-origin",
            cache: "no-store",
            headers: { "content-type": "application/json" },
            body: "{}",
          });
          if (!completion.ok) throw new Error("ONBOARDING_UNAVAILABLE");
        }
        router.push("/dashboard");
        router.refresh();
      } catch (requestError) {
        setError(
          requestError instanceof AuthRequestError
            ? "Kode MFA tidak valid atau sudah kedaluwarsa."
            : "Verifikasi MFA tidak dapat diselesaikan.",
        );
      }
    });
  }

  function beginEnrollment(formData: FormData) {
    setError(null);
    startTransition(async () => {
      try {
        const result = await postAuth<{
          totpURI: string;
          backupCodes: string[];
        }>("/api/auth/two-factor/enable", {
          method: "totp",
          password: String(formData.get("password") ?? ""),
        });
        setEnrollment({
          totpURI: result.totpURI,
          backupCodes: result.backupCodes,
        });
      } catch {
        setError("Pendaftaran MFA membutuhkan sesi dan kata sandi yang valid.");
      }
    });
  }

  if (mode === "enroll" && !enrollment) {
    return (
      <form action={beginEnrollment} className="space-y-4">
        <p className="text-sm text-muted-foreground">
          MFA wajib untuk Super Admin dan Administrator sebelum dashboard dapat
          digunakan.
        </p>
        <label htmlFor="mfa-password" className="text-sm font-medium">
          Konfirmasi kata sandi
        </label>
        <Input
          id="mfa-password"
          name="password"
          type="password"
          autoComplete="current-password"
          required
        />
        <Button type="submit" className="w-full" disabled={pending}>
          {pending ? "Menyiapkan..." : "Mulai pendaftaran MFA"}
        </Button>
        {error ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null}
      </form>
    );
  }

  return (
    <div className="space-y-5">
      {enrollment ? (
        <div className="space-y-4 rounded-lg border bg-muted/30 p-4">
          <p className="text-sm font-medium">
            Tambahkan akun ke aplikasi authenticator.
          </p>
          <code className="block break-all rounded bg-background p-3 text-xs">
            {enrollment.totpURI}
          </code>
          <div>
            <p className="text-sm font-medium">Kode pemulihan</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Simpan kode ini sekarang. Kode tidak ditampilkan lagi.
            </p>
            <code className="mt-2 block whitespace-pre-wrap rounded bg-background p-3 text-xs">
              {enrollment.backupCodes.join("\n")}
            </code>
          </div>
        </div>
      ) : null}
      <form action={verify} className="space-y-3">
        <label htmlFor="mfa-code" className="text-sm font-medium">
          Kode authenticator
        </label>
        <Input
          id="mfa-code"
          name="code"
          inputMode="numeric"
          autoComplete="one-time-code"
          required
        />
        <Button type="submit" className="w-full" disabled={pending}>
          {pending ? "Memverifikasi..." : "Verifikasi"}
        </Button>
      </form>
      {mode === "challenge" ? (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            verify(new FormData(event.currentTarget), true);
          }}
          className="space-y-3 border-t pt-4"
        >
          <label htmlFor="backup-code" className="text-sm font-medium">
            Gunakan kode pemulihan
          </label>
          <Input
            id="backup-code"
            name="code"
            autoComplete="one-time-code"
            required
          />
          <Button
            type="submit"
            variant="outline"
            className="w-full"
            disabled={pending}
          >
            Verifikasi kode pemulihan
          </Button>
        </form>
      ) : null}
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </div>
  );
}
