"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function InvitationOnboardingForm({
  mode,
}: {
  mode: "password" | "complete";
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState<string | null>(null);

  function submit(formData: FormData) {
    setError(null);
    startTransition(async () => {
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
        setError(
          "Onboarding tidak dapat diselesaikan. Periksa sesi dan coba lagi.",
        );
        return;
      }
      if (mode === "password") {
        router.push("/login/mfa-setup?onboarding=1");
      } else {
        router.push("/dashboard");
      }
      router.refresh();
    });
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
          />
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">
          Akun dan MFA sudah siap. Selesaikan aktivasi agar akses aplikasi dapat
          dimulai.
        </p>
      )}
      <Button type="submit" className="w-full" disabled={pending}>
        {pending
          ? "Memproses..."
          : mode === "password"
            ? "Simpan kata sandi"
            : "Aktifkan akses"}
      </Button>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </form>
  );
}
