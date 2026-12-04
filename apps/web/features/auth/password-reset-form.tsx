"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function PasswordResetRequestForm() {
  const [pending, startTransition] = useTransition();
  const [message, setMessage] = useState<string | null>(null);

  function submit(formData: FormData) {
    setMessage(null);
    startTransition(async () => {
      await fetch("/api/auth/request-password-reset", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ email: String(formData.get("email") ?? "") }),
      }).catch(() => null);
      setMessage("Jika alamat email terdaftar, tautan pemulihan akan dikirim.");
    });
  }

  return (
    <form action={submit} className="space-y-4">
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Email</span>
        <Input name="email" type="email" autoComplete="email" required />
      </label>
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? "Memproses..." : "Kirim tautan"}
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
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState<string | null>(null);

  function submit(formData: FormData) {
    setError(null);
    startTransition(async () => {
      const response = await fetch("/api/auth/reset-password", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          token,
          newPassword: String(formData.get("password") ?? ""),
        }),
      }).catch(() => null);
      if (!response?.ok) {
        setError(
          "Tautan tidak valid, sudah digunakan, atau sudah kedaluwarsa.",
        );
        return;
      }
      router.push("/login?password_reset=complete");
    });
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
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? "Menyimpan..." : "Reset kata sandi"}
      </Button>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </form>
  );
}
