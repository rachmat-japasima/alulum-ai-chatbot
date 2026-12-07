"use client";

import { useState, useTransition } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function StaffStatusForm() {
  const [pending, startTransition] = useTransition();
  const [message, setMessage] = useState<string | null>(null);

  function submit(formData: FormData) {
    setMessage(null);
    startTransition(async () => {
      const response = await fetch("/api/auth/staff/status", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          target_user_id: String(formData.get("target_user_id") ?? ""),
          status: String(formData.get("status") ?? "inactive"),
          current_password: String(formData.get("current_password") ?? ""),
        }),
      }).catch(() => null);
      setMessage(
        response?.ok
          ? "Status akun diperbarui dan diaudit."
          : "Perubahan status akun tidak dapat diselesaikan.",
      );
    });
  }

  return (
    <form action={submit} className="space-y-4 rounded-xl border bg-card p-5">
      <h2 className="font-semibold">Aktivasi atau penonaktifan staf</h2>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>ID pengguna aplikasi</span>
        <Input name="target_user_id" placeholder="UUID target" required />
      </label>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>Status</span>
        <select
          name="status"
          className="min-h-9 w-full rounded-md border bg-background px-3 text-sm"
          defaultValue="inactive"
        >
          <option value="inactive">Nonaktifkan</option>
          <option value="active">Aktifkan</option>
        </select>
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
      <Button type="submit" variant="outline" disabled={pending}>
        {pending ? "Memproses..." : "Ubah status"}
      </Button>
      {message ? (
        <p role="status" className="text-sm text-muted-foreground">
          {message}
        </p>
      ) : null}
    </form>
  );
}
