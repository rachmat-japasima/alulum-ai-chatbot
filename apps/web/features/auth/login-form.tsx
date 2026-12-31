"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AuthRequestError, postAuth } from "@/lib/auth/client";
import { ActionFailure, actionFailureMessage } from "@/lib/ui/action-failure";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";

type ApplicationAccessError = {
  error?: { code?: string; message?: string };
};

export function LoginForm() {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);
  const { phase, run } = useActionPhase();

  async function submit(formData: FormData) {
    setError(null);
    try {
      const destination = await run(async () => {
        const result = await postAuth<{
          twoFactorRedirect?: boolean;
          user?: { twoFactorEnabled?: boolean };
        }>("/api/auth/sign-in/email", {
          email: String(formData.get("email") ?? "")
            .trim()
            .toLowerCase(),
          password: String(formData.get("password") ?? ""),
        });
        if (result.twoFactorRedirect) return "/login/two-factor";
        const access = await fetch("/api/v1/auth/me", {
          credentials: "same-origin",
          cache: "no-store",
        });
        if (access.ok) return "/dashboard";
        const body = (await access.json().catch(() => ({}))) as ApplicationAccessError;
        if (body.error?.code === "MFA_REQUIRED") return "/login/mfa-setup";
        if (body.error?.code === "ONBOARDING_REQUIRED") {
          return "/login/mfa-setup?onboarding=1";
        }
        if (access.status === 401) {
          throw new ActionFailure("Sesi tidak valid. Silakan masuk kembali.");
        }
        if (access.status === 403) {
          throw new ActionFailure("Akun ini belum diotorisasi untuk mengakses aplikasi.");
        }
        throw new ActionFailure("Layanan autentikasi aplikasi tidak tersedia. Coba lagi.");
      });
      if (destination === "/login/two-factor") {
        toast.info("Masukkan kode MFA untuk melanjutkan.");
      } else {
        toast.success("Masuk berhasil.");
      }
      router.push(destination);
      router.refresh();
    } catch (requestError) {
      const message =
        requestError instanceof AuthRequestError && requestError.status === 401
          ? "Email atau kata sandi tidak valid."
          : actionFailureMessage(
              requestError,
              "Autentikasi tidak dapat diselesaikan. Coba lagi.",
            );
      setError(message);
      toast.error(message, { key: "login-error" });
    }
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
      <Button
        type="submit"
        className="w-full"
        loading={phase === "pending"}
        success={phase === "success"}
        loadingText="Memproses..."
        successText="Berhasil"
      >
        Masuk
      </Button>
    </form>
  );
}
