"use client";

import Link from "next/link";
import { useEffect, useState, type FormEvent } from "react";
import { ArrowLeft, Check, Pencil } from "lucide-react";
import {
  Callout,
  SkeletonRows,
  UserStatusBadge,
} from "@/components/admin-status";
import { toast } from "@/lib/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  adminErrorMessage,
  createAssignment,
  getAccessCatalog,
  getAdminUser,
  newIdempotencyKey,
  updateAssignment,
  type AccessCatalog,
  type AdminAssignment,
  type AdminUserDetail,
  type AssignmentScopeType,
} from "@/lib/api/admin.ts";
import { apiFetch } from "@/lib/api/client.ts";
import {
  parseEducationUnitsPage,
  type EducationUnit,
} from "@/lib/api/conversations.ts";
import {
  accessNoticeFor,
  updateAccessNotice,
  type AccessNotice,
} from "@/lib/ui/access-notice.ts";

function scopeLabel(scope: AssignmentScopeType): string {
  switch (scope) {
    case "system":
      return "Sistem";
    case "all_units":
      return "Semua unit";
    case "selected_units":
      return "Unit terpilih";
    case "unit":
      return "Satu unit";
  }
}

export function UserAccessDetailView({
  userId,
  canManage,
}: {
  userId: string;
  canManage: boolean;
}) {
  const [user, setUser] = useState<AdminUserDetail | null>(null);
  const [catalog, setCatalog] = useState<AccessCatalog | null>(null);
  const [units, setUnits] = useState<EducationUnit[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<AccessNotice | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      try {
        const [nextUser, nextCatalog] = await Promise.all([
          getAdminUser(userId),
          getAccessCatalog(),
        ]);
        if (!active) return;
        setUser(nextUser);
        setCatalog(nextCatalog);
        try {
          const body = await apiFetch<unknown>("/education-units?status=active&limit=100&offset=0");
          if (active) setUnits(parseEducationUnitsPage(body).units);
        } catch {
          if (active) setUnits([]);
        }
      } catch (caught) {
        if (active) setError(adminErrorMessage(caught));
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [userId, reload]);

  if (loading) {
    return (
      <div className="space-y-4">
        <BackLink />
        <SkeletonRows rows={4} />
      </div>
    );
  }

  if (error || !user) {
    return (
      <div className="space-y-4">
        <BackLink />
        <Callout
          tone="danger"
          action={
            <Button variant="outline" className="h-11" onClick={() => setReload((value) => value + 1)}>
              Coba lagi
            </Button>
          }
        >
          {error ?? "Pengguna tidak dapat dimuat."}
        </Callout>
      </div>
    );
  }

  const unitNames = new Map(units.map((entry) => [entry.id, entry.name]));
  const noticeMessage = accessNoticeFor(notice, userId);

  function scopedNotice(source: string) {
    return (message: string | null) => {
      setNotice((current) =>
        updateAccessNotice(current, { userId, source, message }),
      );
    };
  }

  return (
    <div className="space-y-5">
      <BackLink />
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">
            Kelola akses — {user.display_name}
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            {user.email} · ID pengguna {user.id}
          </p>
        </div>
        <UserStatusBadge status={user.status} />
      </div>

      {noticeMessage ? (
        <Callout tone="success" action={<Button variant="outline" className="h-11" onClick={() => setNotice(null)}>Tutup</Button>}>
          {noticeMessage}
        </Callout>
      ) : null}

      {!canManage ? (
        <Callout tone="warning">
          Anda tidak memiliki izin users.manage/roles.manage. Halaman ini hanya
          menampilkan data baca-saja.
        </Callout>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>Status akun</CardTitle>
        </CardHeader>
        <CardContent>
          <AccountStatusForm
            user={user}
            canManage={canManage}
            onSaved={() => setReload((value) => value + 1)}
          />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Assignment peran &amp; cakupan</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          {user.assignments.length === 0 ? (
            <p className="text-sm text-muted-foreground">Belum ada assignment peran.</p>
          ) : (
            user.assignments.map((assignment) => (
              <div key={assignment.id} className="space-y-2 rounded-xl border p-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <p className="font-medium">{assignment.role_key}</p>
                    <p className="text-xs text-muted-foreground">
                      {scopeLabel(assignment.scope_type)}
                      {assignment.education_unit_ids.length > 0
                        ? ` · ${assignment.education_unit_ids.map((id) => unitNames.get(id) ?? id).join(", ")}`
                        : ""}
                    </p>
                  </div>
                  <span className="text-xs text-muted-foreground">
                    Revisi {assignment.revision} · {assignment.status === "active" ? "Aktif" : "Nonaktif"}
                  </span>
                </div>
                {canManage ? (
                  <AssignmentForm
                    userId={user.id}
                    assignment={assignment}
                    catalog={catalog}
                    units={units}
                    onSaved={() => setReload((value) => value + 1)}
                    onNotice={scopedNotice(assignment.id)}
                  />
                ) : null}
              </div>
            ))
          )}

          {canManage ? (
            <div className="rounded-xl border border-dashed p-4">
              <p className="mb-3 text-sm font-medium">Tambah assignment peran</p>
              <AssignmentForm
                userId={user.id}
                assignment={null}
                catalog={catalog}
                units={units}
                onSaved={() => setReload((value) => value + 1)}
                onNotice={scopedNotice("new-assignment")}
              />
            </div>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Ringkasan izin efektif (baca-saja)</CardTitle>
        </CardHeader>
        <CardContent>
          <div className="flex flex-wrap gap-2">
            {user.effective_permissions.length === 0 ? (
              <span className="text-sm text-muted-foreground">Tidak ada izin aktif.</span>
            ) : (
              user.effective_permissions.map((permission) => (
                <span key={permission} className="rounded-full border px-2.5 py-1 font-mono text-[11px]">
                  {permission}
                </span>
              ))
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

function AssignmentForm({
  userId,
  assignment,
  catalog,
  units,
  onSaved,
  onNotice: setNoticeParent,
}: {
  userId: string;
  assignment: AdminAssignment | null;
  catalog: AccessCatalog | null;
  units: EducationUnit[];
  onSaved: () => void;
  onNotice: (message: string | null) => void;
}) {
  const [roleKey, setRoleKey] = useState("");
  const [scopeType, setScopeType] = useState<AssignmentScopeType>(
    assignment?.scope_type ?? "selected_units",
  );
  const [unitIds, setUnitIds] = useState<string[]>(assignment?.education_unit_ids ?? []);
  const [status, setStatus] = useState<"active" | "inactive">(assignment?.status ?? "active");
  const [idempotencyKey, setIdempotencyKey] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function resetKey() {
    setIdempotencyKey(null);
    setNoticeParent(null);
  }

  function toggleUnit(id: string) {
    resetKey();
    setUnitIds((current) => {
      if (scopeType === "unit") return current.includes(id) ? [] : [id];
      return current.includes(id) ? current.filter((value) => value !== id) : [...current, id];
    });
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    setNoticeParent(null);
    if (scopeType === "selected_units" && unitIds.length === 0) {
      setError("Minimal satu unit harus dipilih untuk cakupan selected_units.");
      return;
    }
    if (scopeType === "unit" && unitIds.length !== 1) {
      setError("Pilih tepat satu unit untuk cakupan unit.");
      return;
    }
    if (!assignment && !roleKey) {
      setError("Pilih peran terlebih dahulu.");
      return;
    }
    const scopedUnits =
      scopeType === "selected_units" || scopeType === "unit" ? unitIds : [];
    const key = idempotencyKey ?? newIdempotencyKey();
    setIdempotencyKey(key);
    setPending(true);
    try {
      if (assignment) {
        await updateAssignment(
          userId,
          assignment.id,
          {
            expected_revision: assignment.revision,
            scope_type: scopeType,
            education_unit_ids: scopedUnits,
            status,
          },
          key,
        );
        setNoticeParent("Assignment diperbarui dan dicatat di audit.");
        toast.success("Assignment diperbarui dan dicatat di audit.");
      } else {
        await createAssignment(
          userId,
          { role_key: roleKey, scope_type: scopeType, education_unit_ids: scopedUnits },
          key,
        );
        setNoticeParent("Assignment dibuat dan dicatat di audit.");
        toast.success("Assignment dibuat dan dicatat di audit.");
      }
      setSaved(true);
      window.setTimeout(() => setSaved(false), 900);
      setIdempotencyKey(null);
      onSaved();
    } catch (caught) {
      const message = adminErrorMessage(caught);
      setError(message);
      toast.error(message);
    } finally {
      setPending(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {assignment ? (
          <div className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Peran</span>
            <p className="flex h-11 items-center rounded-md border bg-muted/40 px-3">
              {assignment.role_key}
            </p>
          </div>
        ) : (
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Peran</span>
            <select
              value={roleKey}
              onChange={(event) => {
                setRoleKey(event.target.value);
                resetKey();
              }}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="" disabled>
                Pilih peran...
              </option>
              {(catalog?.roles ?? []).map((entry) => (
                <option key={entry.key} value={entry.key}>
                  {entry.name}
                </option>
              ))}
            </select>
          </label>
        )}
        <label className="space-y-1.5 text-sm">
          <span className="text-xs font-medium text-muted-foreground">Tipe cakupan</span>
          <select
            value={scopeType}
            onChange={(event) => {
              const next = event.target.value as AssignmentScopeType;
              setScopeType(next);
              if (next === "system" || next === "all_units") setUnitIds([]);
              resetKey();
            }}
            className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <option value="system">Sistem</option>
            <option value="all_units">Semua unit</option>
            <option value="selected_units">Unit terpilih</option>
            <option value="unit">Satu unit</option>
          </select>
        </label>
        {assignment ? (
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Status</span>
            <select
              value={status}
              onChange={(event) => {
                setStatus(event.target.value as "active" | "inactive");
                resetKey();
              }}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="active">Aktif</option>
              <option value="inactive">Nonaktif</option>
            </select>
          </label>
        ) : null}
      </div>

      {scopeType === "selected_units" || scopeType === "unit" ? (
        <fieldset className="space-y-2">
          <legend className="text-xs font-medium text-muted-foreground">
            Unit cakupan {scopeType === "unit" ? "(pilih satu)" : "(pilih minimal satu)"}
          </legend>
          <div className="flex flex-wrap gap-3">
            {units.length === 0 ? (
              <span className="text-xs text-muted-foreground">Daftar unit tidak tersedia.</span>
            ) : (
              units.map((entry) => (
                <label key={entry.id} className="flex min-h-11 items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={unitIds.includes(entry.id)}
                    onChange={() => toggleUnit(entry.id)}
                    className="size-4 accent-[var(--primary)]"
                  />
                  {entry.name}
                </label>
              ))
            )}
          </div>
        </fieldset>
      ) : null}

      {error ? <Callout tone="danger">{error}</Callout> : null}

      <Button
        type="submit"
        className="h-11"
        disabled={!assignment && !roleKey}
        loading={pending}
        success={saved}
        loadingText="Menyimpan..."
        successText="Tersimpan"
      >
        <Check aria-hidden />
        {assignment ? "Simpan assignment" : "Tambah assignment"}
      </Button>
    </form>
  );
}

function AccountStatusForm({
  user,
  canManage,
  onSaved,
}: {
  user: AdminUserDetail;
  canManage: boolean;
  onSaved: () => void;
}) {
  const [status, setStatus] = useState<"active" | "inactive">(user.status);
  const [password, setPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!password) {
      setError("Masukkan kata sandi Super Admin saat ini.");
      return;
    }
    setPending(true);
    setError(null);
    setNotice(null);
    try {
      const response = await fetch("/api/auth/staff/status", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          target_user_id: user.id,
          status,
          current_password: password,
        }),
      });
      const body = (await response.json().catch(() => null)) as
        | { error?: { code?: string } }
        | null;
      if (!response.ok) {
        const code = body?.error?.code;
        const message =
          code === "CURRENT_PASSWORD_INVALID"
            ? "Kata sandi Super Admin saat ini salah."
            : code === "LAST_SUPER_ADMIN"
              ? "Super Admin aktif terakhir tidak dapat dinonaktifkan."
              : "Status akun tidak dapat diubah.";
        setError(message);
        toast.error(message);
        return;
      }
      setPassword("");
      setSaved(true);
      window.setTimeout(() => setSaved(false), 900);
      setNotice("Status akun diperbarui dan dicatat di audit.");
      toast.success("Status akun diperbarui dan dicatat di audit.");
      onSaved();
    } catch {
      const message = "Status akun tidak dapat diubah.";
      setError(message);
      toast.error(message);
    } finally {
      setPending(false);
    }
  }

  if (!canManage) {
    return <p className="text-sm text-muted-foreground">Status saat ini: {user.status === "active" ? "Aktif" : "Nonaktif"}.</p>;
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      <fieldset className="flex flex-wrap gap-6">
        <legend className="sr-only">Status akun</legend>
        {(["active", "inactive"] as const).map((value) => (
          <label key={value} className="flex min-h-11 items-center gap-2 text-sm">
            <input
              type="radio"
              name="account-status"
              checked={status === value}
              onChange={() => setStatus(value)}
              className="size-4 accent-[var(--primary)]"
            />
            {value === "active" ? "Aktif" : "Nonaktif"}
          </label>
        ))}
      </fieldset>
      <label className="block max-w-sm space-y-1.5 text-sm">
        <span className="font-medium">Kata sandi Super Admin saat ini</span>
        <Input
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
          className="h-11"
        />
      </label>
      {error ? <Callout tone="danger">{error}</Callout> : null}
      {notice ? <Callout tone="success">{notice}</Callout> : null}
      <Button
        type="submit"
        className="h-11"
        loading={pending}
        success={saved}
        loadingText="Menyimpan..."
        successText="Tersimpan"
      >
        <Pencil aria-hidden />
        Ubah status akun
      </Button>
    </form>
  );
}

function BackLink() {
  return (
    <Link href="/users" className="inline-flex h-11 items-center gap-2 text-sm font-medium underline-offset-4 hover:underline">
      <ArrowLeft className="size-4" aria-hidden />
      Kembali ke Pengguna &amp; Peran
    </Link>
  );
}
