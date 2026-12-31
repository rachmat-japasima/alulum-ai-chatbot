"use client";

import Link from "next/link";
import { useEffect, useMemo, useState } from "react";
import { BookOpen, Pencil, RotateCcw, Users } from "lucide-react";
import {
  Callout,
  SkeletonRows,
  UserStatusBadge,
} from "@/components/admin-status";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { Input } from "@/components/ui/input";
import { SkeletonCard } from "@/components/ui/skeleton";
import {
  adminErrorMessage,
  getAccessCatalog,
  listAdminUsers,
  type AccessCatalog,
  type AdminUserSummary,
  type PageMeta,
} from "@/lib/api/admin.ts";
import { apiFetch } from "@/lib/api/client.ts";
import {
  parseEducationUnitsPage,
  type EducationUnit,
} from "@/lib/api/conversations.ts";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 20;

export function UsersAccess({ canManage }: { canManage: boolean }) {
  const [status, setStatus] = useState("");
  const [role, setRole] = useState("");
  const [unit, setUnit] = useState("");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [reload, setReload] = useState(0);

  const [items, setItems] = useState<AdminUserSummary[]>([]);
  const [pagination, setPagination] = useState<PageMeta>({ limit: PAGE_SIZE, offset: 0, total: 0 });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [units, setUnits] = useState<EducationUnit[]>([]);
  const [catalog, setCatalog] = useState<AccessCatalog | null>(null);
  const [catalogError, setCatalogError] = useState<string | null>(null);
  const [catalogOpen, setCatalogOpen] = useState(false);

  useEffect(() => {
    let active = true;
    apiFetch<unknown>("/education-units?status=active&limit=100&offset=0")
      .then((body) => {
        if (active) setUnits(parseEducationUnitsPage(body).units);
      })
      .catch(() => undefined);
    getAccessCatalog()
      .then((data) => {
        if (active) {
          setCatalog(data);
          setCatalogError(null);
        }
      })
      .catch((caught) => {
        if (active) setCatalogError(adminErrorMessage(caught));
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      try {
        const result = await listAdminUsers({
          limit: PAGE_SIZE,
          offset: page * PAGE_SIZE,
          status: status || undefined,
          role: role || undefined,
          unit: unit || undefined,
        });
        if (!active) return;
        setItems(result.items);
        setPagination(result.pagination);
      } catch (caught) {
        if (active) setError(adminErrorMessage(caught));
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [status, role, unit, page, reload]);

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return items;
    return items.filter((item) =>
      [item.display_name, item.email].join(" ").toLowerCase().includes(needle),
    );
  }, [items, search]);

  const unitNames = useMemo(
    () => new Map(units.map((entry) => [entry.id, entry.name])),
    [units],
  );
  const hasFilters = Boolean(status || role || unit || search);

  function resetFilters() {
    setStatus("");
    setRole("");
    setUnit("");
    setSearch("");
    setPage(0);
  }

  function scopeLabel(assignment: AdminUserSummary["assignments"][number]): string {
    if (assignment.scope_type === "system") return "Sistem";
    if (assignment.scope_type === "all_units") return "Semua unit";
    if (assignment.education_unit_ids.length === 0) return assignment.scope_type;
    return `Unit · ${assignment.education_unit_ids
      .map((id) => unitNames.get(id) ?? id)
      .join(", ")}`;
  }

  const hasNext = pagination.offset + pagination.limit < pagination.total;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Pengguna &amp; Peran</h1>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
            Daftar pengguna nyata, status akun, dan assignment peran/cakupan. Katalog
            peran bersifat baca-saja; penegakan izin tetap di API Go.
          </p>
        </div>
        <Button
          variant="outline"
          className="h-11"
          onClick={() => setCatalogOpen((value) => !value)}
          aria-expanded={catalogOpen}
        >
          <BookOpen aria-hidden />
          Katalog peran
        </Button>
      </div>

      {catalogOpen ? (
        <Card>
          <CardHeader>
            <CardTitle>Katalog peran &amp; izin</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {catalogError ? (
              <Callout tone="danger">{catalogError}</Callout>
            ) : catalog ? (
              <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                {catalog.roles.map((entry) => (
                  <div key={entry.key} className="rounded-xl border p-4">
                    <div className="flex items-center justify-between gap-2">
                      <p className="font-medium">{entry.name}</p>
                      <span className="text-[11px] text-muted-foreground">
                        {entry.is_system ? "Peran sistem" : "Peran khusus"}
                      </span>
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">{entry.description}</p>
                    <p className="mt-2 text-[11px] font-mono text-muted-foreground">{entry.key}</p>
                    <ul className="mt-2 space-y-1 text-xs">
                      {entry.permissions.map((permission) => (
                        <li key={permission} className="rounded bg-muted px-2 py-1 font-mono">
                          {permission}
                        </li>
                      ))}
                    </ul>
                  </div>
                ))}
              </div>
            ) : (
              <div aria-busy="true" role="status" className="grid gap-3 md:grid-cols-2 xl:grid-cols-3"><span className="sr-only">Memuat katalog…</span>{Array.from({ length: 3 }).map((_, index) => <SkeletonCard key={index} lines={2} />)}</div>
            )}
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardContent className="grid gap-3 p-4 sm:p-5 md:grid-cols-2 lg:grid-cols-4">
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Cari pengguna</span>
            <Input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Cari nama atau email"
              className="h-11"
              aria-label="Cari pengguna"
            />
          </label>
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Peran</span>
            <select
              aria-label="Filter peran"
              value={role}
              onChange={(event) => {
                setRole(event.target.value);
                setPage(0);
              }}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="">Semua peran</option>
              {(catalog?.roles ?? []).map((entry) => (
                <option key={entry.key} value={entry.key}>
                  {entry.name}
                </option>
              ))}
            </select>
          </label>
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Status</span>
            <select
              aria-label="Filter status"
              value={status}
              onChange={(event) => {
                setStatus(event.target.value);
                setPage(0);
              }}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="">Semua status</option>
              <option value="active">Aktif</option>
              <option value="inactive">Nonaktif</option>
            </select>
          </label>
          <label className="space-y-1.5 text-sm">
            <span className="text-xs font-medium text-muted-foreground">Unit</span>
            <select
              aria-label="Filter unit"
              value={unit}
              onChange={(event) => {
                setUnit(event.target.value);
                setPage(0);
              }}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="">Semua unit</option>
              {units.map((entry) => (
                <option key={entry.id} value={entry.id}>
                  {entry.name}
                </option>
              ))}
            </select>
          </label>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground md:col-span-2 lg:col-span-4">
            <span>
              {loading ? "Memuat pengguna..." : `${pagination.total} pengguna dalam kewenangan Anda`}
            </span>
            {hasFilters ? (
              <Button variant="ghost" size="sm" className="h-11" onClick={resetFilters}>
                <RotateCcw aria-hidden />
                Reset filter
              </Button>
            ) : null}
          </div>
        </CardContent>
      </Card>

      {loading ? (
        <SkeletonRows rows={5} />
      ) : error ? (
        <Callout
          tone="danger"
          action={
            <Button variant="outline" className="h-11" onClick={() => setReload((value) => value + 1)}>
              Coba lagi
            </Button>
          }
        >
          {error}
        </Callout>
      ) : filtered.length === 0 ? (
        <EmptyState
          icon={<Users className="size-8" />}
          title={hasFilters ? "Tidak ada pengguna yang cocok" : "Belum ada pengguna"}
          description={
            hasFilters
              ? "Ubah atau reset filter untuk melihat pengguna lain."
              : "Pengguna staf yang terdaftar akan tampil di sini."
          }
          action={
            hasFilters ? (
              <Button variant="outline" className="h-11" onClick={resetFilters}>
                Reset filter
              </Button>
            ) : undefined
          }
        />
      ) : (
        <div className="overflow-hidden rounded-xl border bg-card">
          <ul className="divide-y">
            {filtered.map((user) => (
              <li
                key={user.id}
                className="flex flex-col gap-3 px-4 py-4 lg:flex-row lg:items-center"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <p className="font-medium">{user.display_name}</p>
                    <UserStatusBadge status={user.status} />
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">{user.email}</p>
                </div>
                <div className="flex min-w-0 flex-1 flex-wrap gap-2">
                  {user.assignments.length === 0 ? (
                    <span className="text-xs text-muted-foreground">Belum ada assignment</span>
                  ) : (
                    user.assignments.map((assignment) => (
                      <span
                        key={assignment.id}
                        className="inline-flex flex-wrap items-center gap-1 rounded-lg bg-muted px-2.5 py-1 text-xs"
                      >
                        <span className="font-medium">{assignment.role_key}</span>
                        <span className="text-secondary-foreground">{scopeLabel(assignment)}</span>
                        {assignment.status === "inactive" ? (
                          <span className="text-destructive">(nonaktif)</span>
                        ) : null}
                      </span>
                    ))
                  )}
                </div>
                {canManage ? (
                  <Link
                    href={`/users/${user.id}`}
                    className={cn(buttonVariants({ variant: "outline", size: "sm" }), "h-11 shrink-0")}
                  >
                    <Pencil aria-hidden />
                    Kelola akses
                  </Link>
                ) : (
                  <span className="text-xs text-muted-foreground">Baca-saja</span>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      {!loading && !error && pagination.total > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3 text-xs text-muted-foreground">
          <span>
            Menampilkan {pagination.offset + 1}–
            {Math.min(pagination.offset + pagination.limit, pagination.total)} dari{" "}
            {pagination.total} pengguna
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              className="h-11"
              disabled={page === 0}
              onClick={() => setPage((value) => Math.max(0, value - 1))}
            >
              Sebelumnya
            </Button>
            <Button
              variant="outline"
              size="sm"
              className="h-11"
              disabled={!hasNext}
              onClick={() => setPage((value) => value + 1)}
            >
              Berikutnya
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}
