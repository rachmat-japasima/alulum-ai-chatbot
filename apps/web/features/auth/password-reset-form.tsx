"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ActionFailure, actionFailureMessage } from "@/lib/ui/action-failure";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";

export function PasswordResetRequestForm() {
  const { phase, run } = useActionPhase();
  const [message, setMessage] = useState<string | null>(null);

  async function submit(formData: FormData) {
    setMessage(null);
    try {
      await run(async () => {
        const response = await fetch("/api/auth/request-password-reset", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ email: String(formData.get("email") ?? "") }),
        });
        if (!response.ok) throw new ActionFailure("Permintaan pemulihan tidak dapat diproses.");
      });
      const text = "Jika alamat email terdaftar, tautan pemulihan akan dikirim.";
      setMessage(text);
      toast.success(text);
    } catch (error) {
      const text = actionFailureMessage(
        error,
        "Permintaan pemulihan tidak dapat diproses.",
      );
      setMessage(text);
      toast.error(text);
    }
  }

  return (
    <form action={submit} className="space-y-4">
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Email</span>
        <Input name="email" type="email" autoComplete="email" required />
      </label>
      <Button
        type="submit"
        className="w-full"
        loading={phase === "pending"}
        success={phase === "success"}
        loadingText="Memproses..."
        successText="Terkirim"
      >
        Kirim tautan
      </Button>
      {message ? (
        <p role="status" className="text-sm text-muted-foreground">
          {message}
        </p>
      ) : null}
    </form>
  );
}

export function PasswordResetForm({ token }: { token: string }) {
  const router = useRouter();
  const [error, setError] = useState<string | null>(null);
  const { phase, run } = useActionPhase();

  async function submit(formData: FormData) {
    setError(null);
    try {
      await run(async () => {
        const response = await fetch("/api/auth/reset-password", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            token,
            newPassword: String(formData.get("password") ?? ""),
          }),
        });
        if (!response.ok) {
          throw new ActionFailure(
            "Tautan tidak valid, sudah digunakan, atau sudah kedaluwarsa.",
          );
        }
      });
      toast.success("Kata sandi berhasil diatur ulang.");
      router.push("/login?password_reset=complete");
    } catch (error) {
      const message = actionFailureMessage(
        error,
        "Kata sandi tidak dapat diatur ulang.",
      );
      setError(message);
      toast.error(message);
    }
  }

  return (
    <form action={submit} className="space-y-4">
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Kata sandi baru</span>
        <Input
          name="password"
          type="password"
          minLength={12}
          autoComplete="new-password"
          required
        />
      </label>
      <Button
        type="submit"
        className="w-full"
        loading={phase === "pending"}
        success={phase === "success"}
        loadingText="Menyimpan..."
        successText="Berhasil"
      >
        Reset kata sandi
      </Button>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </form>
  );
}
