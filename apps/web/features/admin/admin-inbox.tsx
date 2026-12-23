"use client";

import Link from "next/link";
import { useEffect, useMemo, useState } from "react";
import { ArrowLeft, ArrowRight, Inbox, RotateCcw } from "lucide-react";
import {
  Callout,
  ConversationStatusBadge,
  ModeBadge,
  SkeletonRows,
} from "@/components/admin-status";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { EmptyState } from "@/components/ui/empty-state";
import {
  adminErrorMessage,
  listAdminAssignees,
  listAdminConversations,
  type AdminConversationSummary,
  type PageMeta,
  type UserRef,
} from "@/lib/api/admin.ts";
import { apiFetch } from "@/lib/api/client.ts";
import {
  formatDateTime,
  parseEducationUnitsPage,
  type EducationUnit,
} from "@/lib/api/conversations.ts";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 20;

export function AdminInbox() {
  const [mode, setMode] = useState("");
  const [assignee, setAssignee] = useState("");
  const [status, setStatus] = useState("");
  const [unit, setUnit] = useState("");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [reload, setReload] = useState(0);

  const [items, setItems] = useState<AdminConversationSummary[]>([]);
  const [pagination, setPagination] = useState<PageMeta>({
    limit: PAGE_SIZE,
    offset: 0,
    total: 0,
  });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [units, setUnits] = useState<EducationUnit[]>([]);
  const [unitsError, setUnitsError] = useState(false);
  const [assignees, setAssignees] = useState<UserRef[]>([]);
  const [assigneesLoading, setAssigneesLoading] = useState(true);
  const [assigneesError, setAssigneesError] = useState<string | null>(null);
  const [assigneesReload, setAssigneesReload] = useState(0);

  useEffect(() => {
    let active = true;
    apiFetch<unknown>("/education-units?status=active&limit=100&offset=0")
      .then((body) => {
        if (!active) return;
        setUnits(parseEducationUnitsPage(body).units);
        setUnitsError(false);
      })
      .catch(() => {
        if (active) setUnitsError(true);
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    let active = true;
    (async () => {
      setAssigneesLoading(true);
      setAssigneesError(null);
      try {
        const result = await listAdminAssignees();
        if (!active) return;
        setAssignees(result);
      } catch (caught) {
        if (!active) return;
        setAssigneesError(adminErrorMessage(caught));
        setAssignees([]);
        setAssignee("");
        setPage(0);
      } finally {
        if (active) setAssigneesLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [assigneesReload]);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      try {
        const result = await listAdminConversations({
          limit: PAGE_SIZE,
          offset: page * PAGE_SIZE,
          mode: mode || undefined,
          assignee: assignee || undefined,
          status: status || undefined,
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
  }, [mode, assignee, status, unit, page, reload]);

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return items;
    return items.filter((item) =>
      [
        item.title,
        item.contact?.display_name ?? "",
        item.contact?.address_masked ?? "",
        item.assignee?.display_name ?? "",
      ]
        .join(" ")
        .toLowerCase()
        .includes(needle),
    );
  }, [items, search]);

  const unitNames = useMemo(
    () => new Map(units.map((entry) => [entry.id, entry.name])),
    [units],
  );

  const hasFilters = Boolean(mode || assignee || status || unit || search);
  const hasNext = pagination.offset + pagination.limit < pagination.total;

  function resetFilters() {
    setMode("");
    setAssignee("");
    setStatus("");
    setUnit("");
    setSearch("");
    setPage(0);
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Percakapan</h1>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
            Semua percakapan dalam cakupan unit Anda. Ambil alih untuk membalas
            sebagai staf; AI dijeda selama mode manusia.
          </p>
        </div>
        <Button
          variant="outline"
          className="h-11"
          onClick={() => setReload((value) => value + 1)}
        >
          Muat ulang
        </Button>
      </div>

      {unitsError ? (
        <Callout tone="warning">
          Daftar unit tidak dapat dimuat. Filter unit dinonaktifkan, tetapi
          daftar percakapan tetap dapat digunakan.
        </Callout>
      ) : null}

      <Card>
        <CardContent className="space-y-4 p-4 sm:p-5">
          {assigneesError ? (
            <Callout
              tone="warning"
              action={
                <Button
                  variant="outline"
                  size="sm"
                  className="h-11"
                  onClick={() => setAssigneesReload((value) => value + 1)}
                >
                  Coba lagi
                </Button>
              }
            >
              Daftar assignee tidak dapat dimuat. Filter assignee dinonaktifkan;
              daftar percakapan tetap dapat digunakan.
            </Callout>
          ) : null}
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Cari</span>
              <Input
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="Cari di halaman ini"
                className="h-11"
                aria-label="Cari percakapan di halaman ini"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Mode handling</span>
              <select
                aria-label="Mode handling"
                value={mode}
                onChange={(event) => {
                  setMode(event.target.value);
                  setPage(0);
                }}
                className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <option value="">Semua mode</option>
                <option value="ai">AI aktif</option>
                <option value="human">Manusia · AI dijeda</option>
              </select>
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Assignee</span>
              <select
                aria-label="Assignee"
                aria-busy={assigneesLoading}
                value={assignee}
                disabled={assigneesLoading || Boolean(assigneesError)}
                onChange={(event) => {
                  setAssignee(event.target.value);
                  setPage(0);
                }}
                className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
              >
                {assigneesLoading ? (
                  <option value="">Memuat assignee...</option>
                ) : assigneesError ? (
                  <option value="">Semua assignee</option>
                ) : (
                  <>
                    <option value="">Semua assignee</option>
                    <option value="me">Saya</option>
                    <option value="unassigned">Belum ditugaskan</option>
                    {assignees.length === 0 ? (
                      <option value="" disabled>
                        Belum ada staf eligible
                      </option>
                    ) : null}
                    {assignees.map((entry) => (
                      <option key={entry.id} value={entry.id}>
                        {entry.display_name}
                      </option>
                    ))}
                  </>
                )}
              </select>
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Status</span>
              <select
                aria-label="Status percakapan"
                value={status}
                onChange={(event) => {
                  setStatus(event.target.value);
                  setPage(0);
                }}
                className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <option value="">Semua status</option>
                <option value="active">Aktif</option>
                <option value="closed">Selesai</option>
                <option value="archived">Diarsipkan</option>
              </select>
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Unit</span>
              <select
                aria-label="Unit"
                value={unit}
                disabled={unitsError || units.length === 0}
                onChange={(event) => {
                  setUnit(event.target.value);
                  setPage(0);
                }}
                className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
              >
                <option value="">Semua unit</option>
                {units.map((entry) => (
                  <option key={entry.id} value={entry.id}>
                    {entry.name}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
            <span>
              {loading
                ? "Memuat percakapan..."
                : search.trim()
                  ? `${filtered.length} dari ${items.length} di halaman ini · ${pagination.total} total percakapan`
                  : `${pagination.total} percakapan · diurutkan berdasarkan aktivitas terakhir`}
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
            <Button
              variant="outline"
              size="sm"
              className="h-11"
              onClick={() => setReload((value) => value + 1)}
            >
              Coba lagi
            </Button>
          }
        >
          {error}
        </Callout>
      ) : filtered.length === 0 ? (
        <EmptyState
          icon={<Inbox className="size-8" />}
          title={hasFilters ? "Tidak ada percakapan yang cocok di halaman ini" : "Belum ada percakapan"}
          description={
            hasFilters
              ? "Pencarian hanya memfilter halaman ini. Ubah atau reset filter, atau buka halaman lain."
              : "Percakapan yang masuk ke unit Anda akan tampil di sini."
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
            {filtered.map((item) => (
              <li key={item.id}>
                <Link
                  href={`/admin/conversations/${item.id}`}
                  className="flex min-h-11 flex-col gap-3 px-4 py-4 transition-colors hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring sm:flex-row sm:items-center"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="truncate font-medium">
                        {item.contact?.display_name || item.title}
                      </p>
                      <ModeBadge mode={item.handling_mode} />
                      <ConversationStatusBadge status={item.status} />
                    </div>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {item.contact?.address_masked ?? item.channel.type} ·{" "}
                      {item.unit_state === "unresolved"
                        ? "Unit belum terdeteksi"
                        : unitNames.get(item.education_unit_id ?? "") ?? "Unit tidak tersedia"}{" "}
                      · {item.assignee ? `Assignee: ${item.assignee.display_name}` : "Belum ditugaskan"}
                    </p>
                    <p className="mt-1 truncate text-xs text-muted-foreground">
                      {item.title}
                      {item.active_run ? ` · AI run ${item.active_run.status}` : ""}
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-3 text-xs text-muted-foreground">
                    <span>
                      {item.last_message_at
                        ? formatDateTime(item.last_message_at)
                        : formatDateTime(item.created_at)}
                    </span>
                    <ArrowRight className="size-4" aria-hidden />
                  </div>
                </Link>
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
            {pagination.total} percakapan
          </span>
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              className="h-11"
              disabled={page === 0}
              onClick={() => setPage((value) => Math.max(0, value - 1))}
            >
              <ArrowLeft aria-hidden />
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
              <ArrowRight aria-hidden />
            </Button>
          </div>
        </div>
      ) : null}
      <Link
        href="/conversations"
        className={cn(buttonVariants({ variant: "ghost", size: "sm" }), "h-11")}
      >
        Percakapan milik saya
      </Link>
    </div>
  );
}
