"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";

type ApplicationAccessError = {
  error?: { code?: string; message?: string };
};

export function LoginForm() {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);
  const [pending, startTransition] = useTransition();

  function submit(formData: FormData) {
    setError(null);
    startTransition(async () => {
      try {
        const result = await postAuth<{
          twoFactorRedirect?: boolean;
          user?: { twoFactorEnabled?: boolean };
        }>("/api/auth/sign-in/email", {
          email: String(formData.get("email") ?? "")
            .trim()
            .toLowerCase(),
          password: String(formData.get("password") ?? ""),
        });
        if (result.twoFactorRedirect) {
          router.push("/login/two-factor");
        } else {
          const access = await fetch("/api/v1/auth/me", {
            credentials: "same-origin",
            cache: "no-store",
          });
          if (access.ok) {
            router.push("/dashboard");
          } else {
            const body = (await access
              .json()
              .catch(() => ({}))) as ApplicationAccessError;
            if (body.error?.code === "MFA_REQUIRED") {
              router.push("/login/mfa-setup");
            } else if (body.error?.code === "ONBOARDING_REQUIRED") {
              router.push("/login/mfa-setup?onboarding=1");
            } else if (access.status === 401) {
              setError("Sesi tidak valid. Silakan masuk kembali.");
            } else if (access.status === 403) {
              setError("Akun ini belum diotorisasi untuk mengakses aplikasi.");
            } else {
              setError(
                "Layanan autentikasi aplikasi tidak tersedia. Coba lagi.",
              );
            }
          }
        }
        router.refresh();
      } catch (requestError) {
        setError(
          requestError instanceof AuthRequestError &&
            requestError.status === 401
            ? "Email atau kata sandi tidak valid."
            : "Autentikasi tidak dapat diselesaikan. Coba lagi.",
        );
      }
    });
  }

  return (
    <form action={submit} className="space-y-4">
      <div className="space-y-1.5">
        <label htmlFor="email" className="text-sm font-medium">
          Email
        </label>
        <Input
          id="email"
          name="email"
          type="email"
          autoComplete="email"
          placeholder="nama@alulum.sch.id"
          required
        />
      </div>
      <div className="space-y-1.5">
        <label htmlFor="password" className="text-sm font-medium">
          Kata sandi
        </label>
        <Input
          id="password"
          name="password"
          type="password"
          autoComplete="current-password"
          minLength={12}
          required
        />
      </div>
      {error ? (
        <p
          role="alert"
          className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive"
        >
          {error}
        </p>
      ) : null}
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? "Memproses..." : "Masuk"}
      </Button>
    </form>
  );
}
