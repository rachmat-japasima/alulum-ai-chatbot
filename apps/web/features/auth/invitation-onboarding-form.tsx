"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";

export function InvitationOnboardingForm({
  mode,
}: {
  mode: "password" | "complete";
}) {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);
  const { phase, run } = useActionPhase();

  async function submit(formData: FormData) {
    setError(null);
    let mfaRequired = false;
    try {
      await run(async () => {
        const path =
          mode === "password"
            ? "/api/auth/onboarding/password"
            : "/api/auth/onboarding/complete";
        const body =
          mode === "password"
            ? { new_password: String(formData.get("password") ?? "") }
            : {};
        const response = await fetch(path, {
          method: "POST",
          credentials: "same-origin",
          cache: "no-store",
          headers: { "content-type": "application/json" },
          body: JSON.stringify(body),
        }).catch(() => null);
        if (!response?.ok) {
          const responseBody = (await response?.json().catch(() => null)) as {
            error?: { code?: string };
          } | null;
          if (
            response?.status === 403 &&
            responseBody?.error?.code === "MFA_REQUIRED"
          ) {
            mfaRequired = true;
            return;
          }
          throw new Error(
            "Onboarding tidak dapat diselesaikan. Periksa sesi dan coba lagi.",
          );
        }
      });
      if (mfaRequired) {
        router.push("/login/mfa-setup?onboarding=1");
        router.refresh();
        return;
      }
      toast.success(
        mode === "password"
          ? "Kata sandi tersimpan. Lanjutkan pendaftaran MFA."
          : "Aktivasi selesai. Selamat datang di dashboard.",
      );
      router.push(
        mode === "password" ? "/login/mfa-setup?onboarding=1" : "/dashboard",
      );
      router.refresh();
    } catch (error) {
      const message =
        error instanceof Error
          ? error.message
          : "Onboarding tidak dapat diselesaikan.";
      setError(message);
      toast.error(message);
    }
  }

  return (
    <form action={submit} className="space-y-4">
      {mode === "password" ? (
        <div className="space-y-1.5">
          <label htmlFor="new-password" className="text-sm font-medium">
            Kata sandi baru
          </label>
          <Input
            id="new-password"
            name="password"
            type="password"
            minLength={12}
            autoComplete="new-password"
            required
            className="h-11"
          />
          <p className="text-xs text-muted-foreground">
            Setelah kata sandi disimpan, Anda akan diarahkan ke langkah keamanan
            akun sesuai peran Anda.
          </p>
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">
          MFA sudah aktif untuk akun ini. Selesaikan aktivasi agar akses
          aplikasi dapat dimulai.
        </p>
      )}
      <Button
        type="submit"
        className="h-11 w-full"
        loading={phase === "pending"}
        success={phase === "success"}
        loadingText="Memproses..."
        successText="Berhasil"
      >
        {mode === "password" ? "Simpan kata sandi" : "Aktifkan akses"}
      </Button>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </form>
  );
}
