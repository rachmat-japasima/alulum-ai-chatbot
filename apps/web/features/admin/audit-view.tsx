"use client";

import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ChevronDown, RotateCcw, ScrollText } from "lucide-react";
import {
  Callout,
  OutcomeBadge,
  SkeletonRows,
} from "@/components/admin-status";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { Input } from "@/components/ui/input";
import {
  adminErrorMessage,
  listAuditEvents,
  safeMetadataEntries,
  type AuditEvent,
  type PageMeta,
} from "@/lib/api/admin.ts";
import { apiFetch } from "@/lib/api/client.ts";
import {
  formatDateTime,
  parseEducationUnitsPage,
  type EducationUnit,
} from "@/lib/api/conversations.ts";

const PAGE_SIZE = 20;

function endOfDay(date: string): string | null {
  if (!date) return null;
  const value = new Date(`${date}T23:59:59.999+07:00`);
  return Number.isNaN(value.getTime()) ? null : new Date(value.getTime() + 1).toISOString();
}

function startOfDay(date: string): string | null {
  if (!date) return null;
  const value = new Date(`${date}T00:00:00+07:00`);
  return Number.isNaN(value.getTime()) ? null : value.toISOString();
}

type Filters = {
  unit: string;
  actor: string;
  action: string;
  resourceType: string;
  resourceId: string;
  from: string;
  to: string;
  outcome: string;
};

const EMPTY_FILTERS: Filters = {
  unit: "",
  actor: "",
  action: "",
  resourceType: "",
  resourceId: "",
  from: "",
  to: "",
  outcome: "",
};

export function AuditView() {
  const [draft, setDraft] = useState<Filters>(EMPTY_FILTERS);
  const [filters, setFilters] = useState<Filters>(EMPTY_FILTERS);
  const [page, setPage] = useState(0);
  const [reload, setReload] = useState(0);
  const [items, setItems] = useState<AuditEvent[]>([]);
  const [pagination, setPagination] = useState<PageMeta>({ limit: PAGE_SIZE, offset: 0, total: 0 });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [units, setUnits] = useState<EducationUnit[]>([]);
  const [expanded, setExpanded] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    apiFetch<unknown>("/education-units?status=active&limit=100&offset=0")
      .then((body) => {
        if (active) setUnits(parseEducationUnitsPage(body).units);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      const from = startOfDay(filters.from);
      const to = endOfDay(filters.to);
      if (filters.from && filters.to && to && from && to <= from) {
        setLoading(false);
        setError("Rentang waktu tidak valid: tanggal mulai harus sebelum tanggal selesai.");
        return;
      }
      try {
        const result = await listAuditEvents({
          limit: PAGE_SIZE,
          offset: page * PAGE_SIZE,
          unit: filters.unit || undefined,
          actor_user_id: filters.actor.trim() || undefined,
          action: filters.action.trim() || undefined,
          resource_type: filters.resourceType.trim() || undefined,
          resource_id: filters.resourceId.trim() || undefined,
          from: from ?? undefined,
          to: to ?? undefined,
          outcome: filters.outcome || undefined,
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
  }, [filters, page, reload]);

  const unitNames = useMemo(
    () => new Map(units.map((entry) => [entry.id, entry.name])),
    [units],
  );

  function applyFilters(event: FormEvent) {
    event.preventDefault();
    setPage(0);
    setFilters({ ...draft });
    setExpanded(null);
  }

  function resetFilters() {
    setDraft(EMPTY_FILTERS);
    setFilters(EMPTY_FILTERS);
    setPage(0);
    setExpanded(null);
  }

  const hasNext = pagination.offset + pagination.limit < pagination.total;
  const hasFilters = Object.values(filters).some(Boolean);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Log Audit</h1>
          <p className="mt-1 max-w-3xl text-sm text-muted-foreground">
            Peristiwa sensitif dalam cakupan unit Anda, terbaru lebih dulu. Secret,
            token, password, credential, prompt, dan reasoning tidak dikembalikan API.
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

      <Card>
        <CardContent className="p-4 sm:p-5">
          <form onSubmit={applyFilters} className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Unit</span>
              <select
                value={draft.unit}
                onChange={(event) => setDraft({ ...draft, unit: event.target.value })}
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
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Aktor (ID pengguna)</span>
              <Input
                value={draft.actor}
                onChange={(event) => setDraft({ ...draft, actor: event.target.value })}
                placeholder="UUID aktor"
                className="h-11"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Action</span>
              <Input
                value={draft.action}
                onChange={(event) => setDraft({ ...draft, action: event.target.value })}
                placeholder="mis. conversation.taken_over"
                className="h-11"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Hasil</span>
              <select
                value={draft.outcome}
                onChange={(event) => setDraft({ ...draft, outcome: event.target.value })}
                className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <option value="">Semua hasil</option>
                <option value="success">Berhasil</option>
                <option value="failure">Gagal</option>
                <option value="denied">Ditolak</option>
                <option value="indeterminate">Tidak pasti</option>
              </select>
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Resource type</span>
              <Input
                value={draft.resourceType}
                onChange={(event) => setDraft({ ...draft, resourceType: event.target.value })}
                placeholder="mis. conversation"
                className="h-11"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Resource ID</span>
              <Input
                value={draft.resourceId}
                onChange={(event) => setDraft({ ...draft, resourceId: event.target.value })}
                placeholder="mis. conversation:aa12c4"
                className="h-11"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Dari tanggal (WIB)</span>
              <Input
                type="date"
                value={draft.from}
                onChange={(event) => setDraft({ ...draft, from: event.target.value })}
                className="h-11"
              />
            </label>
            <label className="space-y-1.5 text-sm">
              <span className="text-xs font-medium text-muted-foreground">Sampai tanggal (WIB)</span>
              <Input
                type="date"
                value={draft.to}
                onChange={(event) => setDraft({ ...draft, to: event.target.value })}
                className="h-11"
              />
            </label>
            <div className="flex flex-wrap items-end gap-2 sm:col-span-2 lg:col-span-4">
              <Button type="submit" className="h-11">
                Terapkan filter
              </Button>
              {hasFilters ? (
                <Button type="button" variant="outline" className="h-11" onClick={resetFilters}>
                  <RotateCcw aria-hidden />
                  Reset
                </Button>
              ) : null}
              <span className="ml-auto text-xs text-muted-foreground">
                Urutan: terbaru lebih dulu
              </span>
            </div>
          </form>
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
      ) : items.length === 0 ? (
        <EmptyState
          icon={<ScrollText className="size-8" />}
          title={hasFilters ? "Tidak ada peristiwa audit yang cocok" : "Belum ada peristiwa audit"}
          description={
            hasFilters
              ? "Ubah filter atau reset untuk melihat peristiwa lain."
              : "Peristiwa audit dalam cakupan Anda akan tampil di sini."
          }
        />
      ) : (
        <div className="space-y-2">
          {items.map((event) => {
            const open = expanded === event.id;
            return (
              <div key={event.id} className="overflow-hidden rounded-xl border bg-card">
                <button
                  type="button"
                  className="flex min-h-11 w-full flex-col gap-2 px-4 py-3 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring lg:flex-row lg:items-center"
                  aria-expanded={open}
                  onClick={() => setExpanded(open ? null : event.id)}
                >
                  <div className="grid min-w-0 flex-1 gap-1 text-sm lg:grid-cols-[10rem_minmax(0,1fr)_minmax(0,1fr)_9rem_6rem_7rem] lg:items-center">
                    <span className="text-xs text-muted-foreground">
                      {formatDateTime(event.created_at)}
                    </span>
                    <span className="truncate font-medium">
                      {event.actor.display_name ?? event.actor.email ?? "Sistem"}
                    </span>
                    <span className="break-all font-mono text-xs">{event.action}</span>
                    <span className="truncate text-xs text-muted-foreground">
                      {event.resource ? `${event.resource.type}:${event.resource.id}` : "—"}
                    </span>
                    <span className="text-xs">
                      {event.education_unit_id
                        ? unitNames.get(event.education_unit_id) ?? "Unit tidak tersedia"
                        : "Sistem"}
                    </span>
                    <OutcomeBadge outcome={event.outcome} />
                  </div>
                  <ChevronDown
                    className={`size-4 shrink-0 text-muted-foreground transition-transform ${open ? "rotate-180" : ""}`}
                    aria-hidden
                  />
                </button>
                {open ? (
                  <div className="border-t bg-muted/20 px-4 py-4 text-sm">
                    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                      <Detail label="ID event" value={event.id} />
                      <Detail label="Failure code" value={event.failure_code ?? "—"} />
                      <Detail label="Request ID" value={event.request_id ?? "—"} />
                      <Detail label="Trace ID" value={event.trace_id ?? "—"} />
                      <Detail label="Resource" value={event.resource ? `${event.resource.type}:${event.resource.id}` : "—"} />
                      <Detail label="Unit ID" value={event.education_unit_id ?? "Sistem / null"} />
                    </div>
                    <div className="mt-4">
                      <p className="text-xs font-semibold uppercase tracking-wider text-muted-foreground">
                        Metadata aman (hasil redaksi API)
                      </p>
                      <SafeMetadata metadata={event.metadata} />
                    </div>
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      )}

      {!loading && !error && pagination.total > 0 ? (
        <div className="flex flex-wrap items-center justify-between gap-3 text-xs text-muted-foreground">
          <span>
            Menampilkan {pagination.offset + 1}–
            {Math.min(pagination.offset + pagination.limit, pagination.total)} dari{" "}
            {pagination.total} peristiwa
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

function SafeMetadata({ metadata }: { metadata: Record<string, unknown> }) {
  const entries = safeMetadataEntries(metadata);
  if (entries.length === 0) {
    return <p className="mt-1 text-sm text-muted-foreground">Tidak ada metadata aman.</p>;
  }
  return (
    <dl className="mt-2 grid gap-2 sm:grid-cols-2">
      {entries.map(([key, value]) => (
        <div key={key} className="rounded-md border bg-card px-3 py-2">
          <dt className="font-mono text-[11px] text-muted-foreground">{key}</dt>
          <dd className="mt-0.5 break-all font-mono text-xs">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Detail({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-[11px] text-muted-foreground">{label}</p>
      <p className="break-all font-mono text-xs">{value}</p>
    </div>
  );
}
