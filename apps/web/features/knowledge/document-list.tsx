"use client";

import { useMemo, useState, type FormEvent } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import {
  AlertTriangle,
  ArrowRight,
  ChevronLeft,
  ChevronRight,
  Search,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { Permission } from "@/lib/auth/types.ts";
import {
  documentNeedsAttention,
  hasPermission,
  listDocuments,
  workflowAttentionLabel,
  type KnowledgeDocumentSummary,
  type KnowledgeUnit,
} from "@/lib/api/knowledge.ts";
import {
  documentSearchSummary,
  formatDate,
  knowledgeErrorCopy,
  statusLabel,
  versionFileMeta,
} from "./format.ts";
import {
  AlertBox,
  EmptyPanel,
  ErrorPanel,
  LoadingPanel,
  StatusBadge,
  useAsync,
} from "./ui.tsx";

const PAGE_SIZE = 50;

type FilterID =
  | "all"
  | "draft"
  | "processing"
  | "pending_review"
  | "changes_requested"
  | "approved"
  | "published"
  | "failed"
  | "archived";

type FilterDefinition = {
  id: FilterID;
  label: string;
  status?: KnowledgeDocumentSummary["status"];
  latestVersionStatus?: KnowledgeDocumentSummary["latest_version_status"];
  latestReviewDecision?: KnowledgeDocumentSummary["latest_review_decision"];
};

const FILTERS: FilterDefinition[] = [
  { id: "all", label: "Semua" },
  { id: "draft", label: "Draf", status: "draft" },
  { id: "processing", label: "Diproses", latestVersionStatus: "processing" },
  {
    id: "pending_review",
    label: "Menunggu tinjauan",
    latestVersionStatus: "pending_review",
  },
  {
    id: "changes_requested",
    label: "Perlu koreksi",
    latestVersionStatus: "pending_review",
    latestReviewDecision: "changes_requested",
  },
  { id: "approved", label: "Disetujui", latestVersionStatus: "approved" },
  { id: "published", label: "Dipublikasikan", status: "published" },
  { id: "failed", label: "Gagal", latestVersionStatus: "failed" },
  { id: "archived", label: "Diarsipkan", status: "archived" },
];

function activeFilter(id: string | null): FilterDefinition {
  return FILTERS.find((filter) => filter.id === id) ?? FILTERS[0];
}

export function DocumentList({
  permissions,
  units,
}: {
  permissions: Permission[];
  units: KnowledgeUnit[];
}) {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [q, setQ] = useState(searchParams.get("q") ?? "");
  const [category, setCategory] = useState(searchParams.get("category") ?? "");

  const filter = activeFilter(searchParams.get("status"));
  const unitId = searchParams.get("unit") ?? "";
  const offset = Math.max(
    0,
    Number.parseInt(searchParams.get("offset") ?? "0", 10) || 0,
  );
  const page = Math.floor(offset / PAGE_SIZE) + 1;

  const queryKey = searchParams.toString();
  const canCreate = hasPermission(permissions, "knowledge.create");
  const unitNames = useMemo(
    () => new Map(units.map((unit) => [unit.id, unit.name])),
    [units],
  );

  const { state, reload } = useAsync(queryKey, () =>
    listDocuments({
      limit: PAGE_SIZE,
      offset,
      status: filter.status,
      latestVersionStatus: filter.latestVersionStatus,
      latestReviewDecision: filter.latestReviewDecision,
      educationUnitId: unitId || undefined,
      category: category.trim() || undefined,
      q: q.trim() || undefined,
    }),
  );

  const attention = useAsync("attention", () =>
    listDocuments({ limit: 1, offset: 0, jobAttention: true }),
  );

  function setParam(name: string, value: string | null) {
    const next = new URLSearchParams(searchParams.toString());
    if (value) next.set(name, value);
    else next.delete(name);
    if (name !== "offset") next.delete("offset");
    const suffix = next.toString();
    router.replace(suffix ? `/knowledge?${suffix}` : "/knowledge", {
      scroll: false,
    });
  }

  function selectFilter(id: FilterID) {
    setParam("status", id === "all" ? null : id);
  }

  function submitFilters(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const next = new URLSearchParams(searchParams.toString());
    if (q.trim()) next.set("q", q.trim());
    else next.delete("q");
    if (category.trim()) next.set("category", category.trim());
    else next.delete("category");
    next.delete("offset");
    router.replace(`/knowledge?${next.toString()}`, { scroll: false });
  }

  function clearFilters() {
    setQ("");
    setCategory("");
    router.replace("/knowledge", { scroll: false });
  }

  const filtersActive = Boolean(
    q.trim() || category.trim() || unitId || filter.id !== "all",
  );

  return (
    <div className="space-y-6 pb-20 sm:pb-0">
      <PageHeader
        title="Basis Pengetahuan"
        description="Dokumen sumber, versi, dan status publikasi yang dipakai untuk jawaban AI."
        actions={
          <>
            <Link
              href="/knowledge/queue"
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-11 min-w-11",
              )}
            >
              Antrean proses
            </Link>
            {canCreate ? (
              <Link
                href="/knowledge/upload"
                className={cn(
                  buttonVariants({ variant: "default", size: "sm" }),
                  "h-11 min-w-11",
                )}
              >
                Unggah dokumen
              </Link>
            ) : null}
          </>
        }
      />

      {attention.state.status === "ready" &&
      attention.state.data.pagination.total > 0 ? (
        <AlertBox
          tone="warning"
          title="Perlu tindakan"
          action={
            <Link
              href="/knowledge/queue?attention=1"
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-11 min-w-11",
              )}
            >
              Buka antrean
              <ArrowRight aria-hidden />
            </Link>
          }
        >
          {attention.state.data.pagination.total} dokumen memerlukan perhatian
          pada pemrosesan atau tinjauan.
        </AlertBox>
      ) : null}

      <section className="space-y-4 rounded-xl border bg-card p-4 shadow-sm sm:p-5">
        <form
          onSubmit={submitFilters}
          className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4"
        >
          <div className="space-y-1.5 lg:col-span-2">
            <label htmlFor="knowledge-search" className="text-sm font-medium">
              Cari dokumen
            </label>
            <div className="relative">
              <Search
                className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
                aria-hidden
              />
              <Input
                id="knowledge-search"
                value={q}
                onChange={(event) => setQ(event.target.value)}
                maxLength={200}
                placeholder="Cari judul atau isi dokumen"
                className="h-11 pl-9"
              />
            </div>
          </div>
          <div className="space-y-1.5">
            <label htmlFor="knowledge-unit" className="text-sm font-medium">
              Unit
            </label>
            <select
              id="knowledge-unit"
              value={unitId}
              onChange={(event) => setParam("unit", event.target.value || null)}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 py-1 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <option value="">Semua unit</option>
              {units.map((unit) => (
                <option key={unit.id} value={unit.id}>
                  {unit.name}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <label htmlFor="knowledge-category" className="text-sm font-medium">
              Kategori
            </label>
            <Input
              id="knowledge-category"
              value={category}
              onChange={(event) => setCategory(event.target.value)}
              maxLength={100}
              placeholder="Semua kategori"
              className="h-11"
            />
          </div>
          <div className="flex flex-wrap gap-2 sm:col-span-2 lg:col-span-4">
            <Button type="submit" variant="secondary" className="h-11 min-w-11">
              Terapkan filter
            </Button>
            <Button
              type="button"
              variant="ghost"
              className="h-11 min-w-11"
              onClick={clearFilters}
            >
              Hapus semua filter
            </Button>
          </div>
        </form>

        <div className="sm:hidden">
          <label
            htmlFor="knowledge-status-mobile"
            className="text-sm font-medium"
          >
            Status
          </label>
          <select
            id="knowledge-status-mobile"
            value={filter.id}
            onChange={(event) => selectFilter(event.target.value as FilterID)}
            className="mt-1.5 flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm"
          >
            {FILTERS.map((item) => (
              <option key={item.id} value={item.id}>
                {item.label}
              </option>
            ))}
          </select>
        </div>

        <div
          className="hidden gap-2 overflow-x-auto pb-1 sm:flex"
          role="group"
          aria-label="Filter status dokumen"
        >
          {FILTERS.map((item) => (
            <button
              key={item.id}
              type="button"
              aria-pressed={filter.id === item.id}
              onClick={() => selectFilter(item.id)}
              className={cn(
                "inline-flex h-11 shrink-0 items-center rounded-full border px-4 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                filter.id === item.id
                  ? "border-transparent bg-primary text-primary-foreground"
                  : "bg-card text-foreground hover:bg-accent",
              )}
            >
              {item.label}
            </button>
          ))}
        </div>
      </section>

      {state.status === "loading" ? (
        <LoadingPanel label="Memuat daftar dokumen…" />
      ) : state.status === "error" ? (
        <ErrorPanel
          title="Daftar dokumen tidak dapat dimuat"
          message={knowledgeErrorCopy(state.error)}
          onRetry={reload}
          backHref="/dashboard"
        />
      ) : state.data.documents.length === 0 ? (
        <EmptyPanel
          title={
            filtersActive ? "Tidak ada dokumen yang cocok" : "Belum ada dokumen"
          }
          description={
            filtersActive
              ? `Filter aktif: ${documentSearchSummary({
                  q: q.trim(),
                  category: category.trim(),
                  statusLabel:
                    filter.id === "all" ? undefined : filter.label,
                })}. Coba kata kunci yang lebih pendek atau pilih status lain.`
              : "Unggah dokumen pertama untuk mulai membangun sumber jawaban AI. Setiap versi harus melalui tinjauan sebelum dipublikasikan."
          }
          action={
            filtersActive ? (
              <Button
                variant="outline"
                className="h-11 min-w-11"
                onClick={clearFilters}
              >
                Hapus semua filter
              </Button>
            ) : canCreate ? (
              <Link
                href="/knowledge/upload"
                className={cn(
                  buttonVariants({ variant: "default" }),
                  "h-11 min-w-11",
                )}
              >
                Unggah dokumen pertama
              </Link>
            ) : undefined
          }
        />
      ) : (
        <>
          <div className="hidden overflow-hidden rounded-xl border bg-card shadow-sm lg:block">
            <table className="w-full text-sm">
              <caption className="sr-only">
                Daftar dokumen pengetahuan, urut berdasarkan pembaruan terakhir.
              </caption>
              <thead className="border-b bg-muted/40 text-left text-xs text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Dokumen
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Unit
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Status
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Diperbarui
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Aksi
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {state.data.documents.map((document) => (
                  <DocumentRow
                    key={document.id}
                    document={document}
                    unitName={unitNames.get(document.education_unit_id)}
                  />
                ))}
              </tbody>
            </table>
          </div>

          <ul className="space-y-3 lg:hidden">
            {state.data.documents.map((document) => (
              <li
                key={document.id}
                className="rounded-xl border bg-card p-4 shadow-sm"
              >
                <DocumentCard
                  document={document}
                  unitName={unitNames.get(document.education_unit_id)}
                />
              </li>
            ))}
          </ul>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-xs text-muted-foreground">
              Menampilkan{" "}
              {state.data.pagination.total === 0
                ? "0"
                : `${state.data.pagination.offset + 1}–${Math.min(
                    state.data.pagination.offset + state.data.pagination.limit,
                    state.data.pagination.total,
                  )}`}{" "}
              dari {state.data.pagination.total} dokumen
            </p>
            <nav aria-label="Halaman dokumen" className="flex gap-2">
              <Button
                variant="outline"
                className="h-11 min-w-11"
                disabled={page <= 1}
                onClick={() =>
                  setParam(
                    "offset",
                    offset - PAGE_SIZE > 0 ? String(offset - PAGE_SIZE) : null,
                  )
                }
              >
                <ChevronLeft aria-hidden />
                Sebelumnya
              </Button>
              <Button
                variant="outline"
                className="h-11 min-w-11"
                disabled={
                  state.data.pagination.offset +
                    state.data.pagination.limit >=
                  state.data.pagination.total
                }
                onClick={() => setParam("offset", String(offset + PAGE_SIZE))}
              >
                Berikutnya
                <ChevronRight aria-hidden />
              </Button>
            </nav>
          </div>
        </>
      )}
    </div>
  );
}

function StatusGroup({ document }: { document: KnowledgeDocumentSummary }) {
  const decision = document.latest_review_decision;
  const needsCorrection =
    document.latest_version_status === "pending_review" &&
    decision === "changes_requested";
  const latestDiffers = document.latest_version_status !== document.status;
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {needsCorrection && !latestDiffers ? null : (
        <StatusBadge status={document.status} />
      )}
      {latestDiffers || needsCorrection ? (
        <StatusBadge
          status={document.latest_version_status}
          decision={decision}
        />
      ) : null}
      {documentNeedsAttention(document) ? (
        <span className="inline-flex items-center gap-1 text-xs font-medium text-amber-700 dark:text-amber-300">
          <AlertTriangle className="size-3.5" aria-hidden />
          {workflowAttentionLabel(document)}
        </span>
      ) : null}
    </div>
  );
}

function DocumentRow({
  document,
  unitName,
}: {
  document: KnowledgeDocumentSummary;
  unitName?: string;
}) {
  return (
    <tr className="align-top transition-colors hover:bg-muted/30">
      <td className="px-4 py-3">
        <Link
          href={`/knowledge/${document.id}`}
          className="font-medium underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {document.title}
        </Link>
        <p className="mt-1 text-xs text-muted-foreground">
          {versionFileMeta(
            document.latest_version.original_filename,
            document.latest_version.mime_type,
            document.latest_version.size_bytes,
            document.latest_version.version_number,
          )}
        </p>
      </td>
      <td className="px-4 py-3 text-sm text-muted-foreground">
        {unitName ?? "Unit tidak tersedia"}
      </td>
      <td className="px-4 py-3">
        <StatusGroup document={document} />
      </td>
      <td className="px-4 py-3 text-sm text-muted-foreground">
        {formatDate(document.updated_at)}
      </td>
      <td className="px-4 py-3">
        <Link
          href={`/knowledge/${document.id}`}
          className={cn(
            buttonVariants({ variant: "outline", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          Lihat
        </Link>
      </td>
    </tr>
  );
}

function DocumentCard({
  document,
  unitName,
}: {
  document: KnowledgeDocumentSummary;
  unitName?: string;
}) {
  return (
    <div className="space-y-3">
      <div className="flex items-start justify-between gap-3">
        <Link
          href={`/knowledge/${document.id}`}
          className="min-w-0 text-sm font-semibold underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {document.title}
        </Link>
        <Link
          href={`/knowledge/${document.id}`}
          className={cn(
            buttonVariants({ variant: "outline", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          Lihat
        </Link>
      </div>
      <p className="text-xs text-muted-foreground">
        {versionFileMeta(
          document.latest_version.original_filename,
          document.latest_version.mime_type,
          document.latest_version.size_bytes,
          document.latest_version.version_number,
        )}
      </p>
      <StatusGroup document={document} />
      <p className="text-xs text-muted-foreground">
        {unitName ?? "Unit tidak tersedia"} · Diperbarui{" "}
        {formatDate(document.updated_at)}
      </p>
    </div>
  );
}

export { statusLabel };
