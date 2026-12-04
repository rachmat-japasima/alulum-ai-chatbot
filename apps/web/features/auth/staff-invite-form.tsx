"use client";

import { useState, useTransition } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export function StaffInviteForm() {
  const [pending, startTransition] = useTransition();
  const [message, setMessage] = useState<string | null>(null);

  function submit(formData: FormData) {
    setMessage(null);
    startTransition(async () => {
      const scope = String(formData.get("scope_type") ?? "unit");
      const unitIDs =
        scope === "all_units"
          ? []
          : String(formData.get("education_unit_ids") ?? "")
              .split(",")
              .map((value) => value.trim())
              .filter(Boolean);
      const response = await fetch("/api/auth/staff/invitations", {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          email: String(formData.get("email") ?? ""),
          display_name: String(formData.get("display_name") ?? ""),
          role_key: String(formData.get("role_key") ?? "authorized_staff"),
          scope_type: scope,
          education_unit_ids: unitIDs,
        }),
      }).catch(() => null);
      if (response?.status === 201) {
        setMessage(
          "Undangan dibuat dan dikirim. Token tidak ditampilkan di browser.",
        );
        return;
      }
      const body = (await response?.json().catch(() => null)) as {
        error?: { code?: string };
      } | null;
      setMessage(
        body?.error?.code === "INVITATION_ALREADY_PENDING"
          ? "Undangan aktif untuk email tersebut sudah ada."
          : "Undangan tidak dapat dibuat.",
      );
    });
  }

  return (
    <form action={submit} className="space-y-4 rounded-xl border bg-card p-5">
      <div className="grid gap-4 md:grid-cols-2">
        <label className="space-y-1.5 text-sm font-medium">
          <span>Email staf</span>
          <Input name="email" type="email" autoComplete="off" required />
        </label>
        <label className="space-y-1.5 text-sm font-medium">
          <span>Nama</span>
          <Input name="display_name" maxLength={160} required />
        </label>
        <label className="space-y-1.5 text-sm font-medium">
          <span>Peran aplikasi</span>
          <select
            name="role_key"
            className="min-h-9 w-full rounded-md border bg-background px-3 text-sm"
            defaultValue="authorized_staff"
          >
            <option value="authorized_staff">Authorized Staff</option>
            <option value="administrator">Administrator</option>
          </select>
        </label>
        <label className="space-y-1.5 text-sm font-medium">
          <span>Cakupan</span>
          <select
            name="scope_type"
            className="min-h-9 w-full rounded-md border bg-background px-3 text-sm"
            defaultValue="unit"
          >
            <option value="unit">Satu unit</option>
            <option value="selected_units">Unit terpilih</option>
            <option value="all_units">Semua unit, Administrator saja</option>
          </select>
        </label>
      </div>
      <label className="block space-y-1.5 text-sm font-medium">
        <span>ID unit, pisahkan dengan koma</span>
        <Input name="education_unit_ids" placeholder="UUID unit" />
      </label>
      <Button type="submit" disabled={pending}>
        {pending ? "Mengirim..." : "Kirim undangan"}
      </Button>
      {message ? (
        <p role="status" className="text-sm text-muted-foreground">
          {message}
        </p>
      ) : null}
    </form>
  );
}
