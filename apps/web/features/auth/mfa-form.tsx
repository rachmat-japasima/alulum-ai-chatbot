"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { TotpQr } from "@/features/auth/totp-qr";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";
import { formatSetupKey, parseTotpSetup } from "@/lib/auth/totp";

type MfaMode = "challenge" | "enroll";

export function MfaForm({
  mode,
  onboarding = false,
  redirectTo = "/dashboard",
}: {
  mode: MfaMode;
  onboarding?: boolean;
  redirectTo?: string;
}) {
  const router = useRouter();
  const { phase, run } = useActionPhase();
  const pending = phase === "pending";
  const [error, setError] = useState<string | null>(null);
  const [enrollment, setEnrollment] = useState<{
    totpURI: string;
    backupCodes: string[];
  } | null>(null);

  async function verify(formData: FormData, backupCode = false) {
    setError(null);
    try {
      await run(async () => {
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
      });
      toast.success("Verifikasi MFA berhasil.");
      router.push(redirectTo);
      router.refresh();
    } catch (requestError) {
      const message =
        requestError instanceof AuthRequestError
          ? "Kode MFA tidak valid atau sudah kedaluwarsa."
          : "Verifikasi MFA tidak dapat diselesaikan.";
      setError(message);
      toast.error(message);
    }
  }

  async function beginEnrollment(formData: FormData) {
    setError(null);
    try {
      const result = await run(async () =>
        postAuth<{
          totpURI: string;
          backupCodes: string[];
        }>("/api/auth/two-factor/enable", {
          method: "totp",
          password: String(formData.get("password") ?? ""),
        }),
      );
      setEnrollment({
        totpURI: result.totpURI,
        backupCodes: result.backupCodes,
      });
      toast.success("Pendaftaran MFA dimulai. Pindai kode QR.");
    } catch {
      const message =
        "Pendaftaran MFA membutuhkan sesi dan kata sandi yang valid.";
      setError(message);
      toast.error(message);
    }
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
          minLength={12}
          required
        />
        <Button type="submit" className="h-11 w-full" loading={pending} success={phase === "success"} loadingText="Menyiapkan..." successText="Siap">Mulai pendaftaran MFA</Button>
        {error ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null}
      </form>
    );
  }

  const setup = enrollment ? parseTotpSetup(enrollment.totpURI) : null;

  return (
    <div className="space-y-5">
      {enrollment ? (
        <div className="space-y-4 rounded-lg border bg-muted/30 p-4">
          <p className="text-sm font-medium">
            Pindai kode QR dengan aplikasi authenticator.
          </p>
          <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
            <TotpQr
              totpURI={enrollment.totpURI}
              alt={`Kode QR pendaftaran authenticator untuk ${setup?.issuer ?? "Al-Ulum"}${setup?.account ? ` akun ${setup.account}` : ""}`}
            />
            <div className="min-w-0 flex-1 space-y-2">
              <p className="text-sm font-medium">Atau masukkan kunci manual</p>
              <dl className="space-y-1 text-xs text-muted-foreground">
                {setup ? (
                  <>
                    <div>
                      <dt className="inline font-medium text-foreground">Akun: </dt>
                      <dd className="inline break-words">
                        {setup.issuer}
                        {setup.account ? ` · ${setup.account}` : ""}
                      </dd>
                    </div>
                    <div>
                      <dt className="inline font-medium text-foreground">
                        Jenis kunci:{" "}
                      </dt>
                      <dd className="inline">
                        Berbasis waktu · {setup.digits} digit · {setup.period} detik
                      </dd>
                    </div>
                  </>
                ) : null}
              </dl>
              {setup ? (
                <>
                  <p className="text-xs text-muted-foreground">
                    Gunakan kunci ini jika kamera tidak dapat memindai kode QR.
                  </p>
                  <code
                    data-testid="totp-setup-key"
                    className="block select-all break-all rounded bg-background p-3 font-mono text-sm"
                  >
                    {formatSetupKey(setup.secret)}
                  </code>
                </>
              ) : (
                <p className="text-xs text-destructive">
                  Kunci setup manual tidak dapat dibaca. Coba mulai pendaftaran
                  ulang atau gunakan kode QR.
                </p>
              )}
            </div>
          </div>
          <div>
            <p className="text-sm font-medium">Kode pemulihan</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Simpan kode ini sekarang. Kode hanya ditampilkan selama
              pendaftaran dan tidak ditampilkan lagi.
            </p>
            <code
              data-testid="mfa-backup-codes"
              className="mt-2 block whitespace-pre-wrap rounded bg-background p-3 text-xs"
            >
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
        <Button type="submit" className="h-11 w-full" loading={pending} success={phase === "success"} loadingText="Memverifikasi..." successText="Ter verifikasi">Verifikasi</Button>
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
            className="h-11 w-full"
            loading={pending}
            success={phase === "success"}
            loadingText="Memverifikasi..."
            successText="Terverifikasi"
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
