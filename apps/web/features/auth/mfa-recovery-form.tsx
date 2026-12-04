"use client";

import { useState, useTransition } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function MfaRecoveryForm() {
  const [pending, startTransition] = useTransition();
  const [message, setMessage] = useState<string | null>(null);

  function submit(formData: FormData) {
    setMessage(null);
    startTransition(async () => {
      const response = await fetch("/api/auth/recovery/mfa", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          target_user_id: String(formData.get("target_user_id") ?? ""),
          current_password: String(formData.get("current_password") ?? ""),
          reason: String(formData.get("reason") ?? ""),
        }),
      }).catch(() => null);
      setMessage(
        response?.ok
          ? "MFA target telah direset, semua sesinya dicabut, dan email pemulihan kata sandi dikirim."
          : "Pemulihan tidak dijalankan. Periksa otoritas, kata sandi, target, dan status pemulihan.",
      );
    });
  }

  return (
    <form
      action={submit}
      className="space-y-4 rounded-xl border border-destructive/30 bg-destructive/5 p-5"
    >
      <div>
        <h2 className="font-semibold">Pemulihan MFA yang dikendalikan</h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Hanya Super Admin. Target harus pengguna aktif lain. Tindakan ini
          dicatat dan mencabut semua sesi target.
        </p>
      </div>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>ID pengguna aplikasi</span>
        <Input name="target_user_id" placeholder="UUID target" required />
      </label>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Kata sandi Super Admin saat ini</span>
        <Input
          name="current_password"
          type="password"
          autoComplete="current-password"
          required
        />
      </label>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Alasan dan bukti verifikasi</span>
        <Input name="reason" minLength={10} maxLength={500} required />
      </label>
      <Button type="submit" variant="outline" disabled={pending}>
        {pending ? "Memproses..." : "Reset MFA target"}
      </Button>
      {message ? (
        <p role="status" className="text-sm text-muted-foreground">
          {message}
        </p>
      ) : null}
    </form>
  );
}
