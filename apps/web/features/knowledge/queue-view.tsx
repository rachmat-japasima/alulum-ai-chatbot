"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import {
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  RefreshCw,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import {
  hasKnowledgeUnitPermission,
  listDocuments,
  reprocessVersion,
  type KnowledgeDocumentSummary,
  type KnowledgeRoleScope,
  type KnowledgeUnit,
  type KnowledgeVersionStatus,
} from "@/lib/api/knowledge.ts";
import {
  ageLabel,
  formatDateTime,
  isNonReprocessableFailureCode,
  jobStateLabel,
  knowledgeErrorCopy,
  versionFileMeta,
} from "./format.ts";
import {
  AlertBox,
  EmptyPanel,
  ErrorPanel,
  LoadingPanel,
  StatusBadge,
  Toast,
  useAsync,
} from "./ui.tsx";

const PAGE_SIZE = 50;

type QueueTab = "processing" | "pending_review" | "failed" | "attention";

const QUEUE_TABS: Array<{ id: QueueTab; label: string }> = [
  { id: "processing", label: "Diproses" },
  { id: "pending_review", label: "Menunggu tinjauan" },
  { id: "failed", label: "Gagal" },
  { id: "attention", label: "Perlu perhatian" },
];

export function QueueView({
  variant,
  roles,
  units,
}: {
  variant: "queue" | "review";
  roles: KnowledgeRoleScope[];
  units: KnowledgeUnit[];
}) {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [toast, setToast] = useState<{
    message: string;
    tone: "success" | "warning" | "danger";
  } | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [doneId, setDoneId] = useState<string | null>(null);

  const attention = searchParams.get("attention") === "1";
  const statusParam = searchParams.get("status");
  const tab: QueueTab =
    variant === "review"
      ? "pending_review"
      : attention
        ? "attention"
        : statusParam === "failed" ||
            statusParam === "pending_review" ||
            statusParam === "processing"
          ? statusParam
          : "processing";
  const offset = Math.max(
    0,
    Number.parseInt(searchParams.get("offset") ?? "0", 10) || 0,
  );
  const page = Math.floor(offset / PAGE_SIZE) + 1;
  const unitId = searchParams.get("unit") ?? "";
  const unitNames = new Map(units.map((unit) => [unit.id, unit.name]));

  const { state, reload } = useAsync(
    `${variant}:${searchParams.toString()}`,
    () =>
      listDocuments({
        limit: PAGE_SIZE,
        offset,
        jobAttention: tab === "attention",
        latestVersionStatus:
          tab === "attention" ? undefined : (tab as KnowledgeVersionStatus),
        educationUnitId: unitId || undefined,
      }),
  );

  const attentionCount = useAsync("queue-attention-count", () =>
    listDocuments({ limit: 1, jobAttention: true }),
  );

  function setTab(next: QueueTab) {
    const params = new URLSearchParams(searchParams.toString());
    params.delete("offset");
    params.delete("attention");
    if (next === "attention") params.set("attention", "1");
    else if (next === "pending_review") params.set("status", next);
    else if (next === "failed") params.set("status", "failed");
    else params.delete("status");
    const suffix = params.toString();
    router.replace(
      suffix
        ? `/knowledge/${variant === "review" ? "review" : "queue"}?${suffix}`
        : `/knowledge/${variant === "review" ? "review" : "queue"}`,
      { scroll: false },
    );
  }

  function setOffset(next: number) {
    const params = new URLSearchParams(searchParams.toString());
    if (next > 0) params.set("offset", String(next));
    else params.delete("offset");
    const suffix = params.toString();
    router.replace(
      `${variant === "review" ? "/knowledge/review" : "/knowledge/queue"}${
        suffix ? `?${suffix}` : ""
      }`,
      { scroll: false },
    );
  }

  async function reprocess(doc: KnowledgeDocumentSummary) {
    setBusyId(doc.id);
    setToast(null);
    try {
      const result = await reprocessVersion(
        doc.id,
        doc.latest_version.id,
        doc.latest_version.revision,
      );
      setToast({
        message: result.discarded_manual_edit
          ? "Proses ulang diterima. Koreksi manual dibuang dan versi kembali Diproses."
          : "Proses ulang diterima. Versi kembali Diproses.",
        tone: "success",
      });
      setDoneId(doc.id);
      window.setTimeout(() => setDoneId(null), 900);
      reload();
    } catch (error) {
      setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
      reload();
    } finally {
      setBusyId(null);
    }
  }

  const title =
    variant === "review" ? "Tinjauan Pengetahuan" : "Antrean pemrosesan";
  const description =
    variant === "review"
      ? "Versi yang selesai diproses dan siap ditinjau. Self-review diizinkan bila akun memegang knowledge.review."
      : "Pantau ekstraksi dan kegagalan. Versi yang sudah dipublikasikan tidak berubah saat proses ulang.";

  return (
    <div className="space-y-6 pb-20 sm:pb-0">
      <PageHeader
        title={title}
        description={description}
        actions={
          <Link
            href="/knowledge"
            className={cn(
              buttonVariants({ variant: "outline", size: "sm" }),
              "h-11 min-w-11",
            )}
          >
            {variant === "review" ? "Basis Pengetahuan" : "Kembali ke daftar"}
          </Link>
        }
      />

      {toast ? (
        <Toast
          message={toast.message}
          tone={toast.tone}
          onClose={() => setToast(null)}
        />
      ) : null}

      {variant === "queue" ? (
        <AlertBox tone="info" title="Aman untuk dicoba ulang">
          Proses ulang membuat percobaan baru pada versi kerja yang sama. Versi
          yang sudah dipublikasikan tidak ditimpa.
        </AlertBox>
      ) : null}

      {variant === "queue" &&
      attentionCount.state.status === "ready" &&
      attentionCount.state.data.pagination.total > 0 ? (
        <AlertBox tone="warning" title="Perlu tindakan">
          {attentionCount.state.data.pagination.total} dokumen memerlukan
          perhatian pada pemrosesan atau tinjauan.
        </AlertBox>
      ) : null}

      {variant === "queue" ? (
        <div
          role="group"
          aria-label="Filter antrean"
          className="flex gap-2 overflow-x-auto pb-1"
        >
          {QUEUE_TABS.map((item) => (
            <button
              key={item.id}
              type="button"
              aria-pressed={tab === item.id}
              onClick={() => setTab(item.id)}
              className={cn(
                "inline-flex h-11 shrink-0 items-center rounded-full border px-4 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === item.id
                  ? "border-transparent bg-primary text-primary-foreground"
                  : "bg-card hover:bg-accent",
              )}
            >
              {item.label}
            </button>
          ))}
        </div>
      ) : null}

      {state.status === "loading" ? (
        <LoadingPanel label="Memuat antrean…" />
      ) : state.status === "error" ? (
        <ErrorPanel
          title="Antrean tidak dapat dimuat"
          message={knowledgeErrorCopy(state.error)}
          onRetry={reload}
          backHref="/knowledge"
        />
      ) : state.data.documents.length === 0 ? (
        <EmptyPanel
          title={
            variant === "review"
              ? "Tidak ada dokumen menunggu tinjauan"
              : tab === "attention"
                ? "Tidak ada pekerjaan yang perlu perhatian"
                : "Antrean kosong"
          }
          description={
            variant === "review"
              ? "Dokumen yang selesai diproses akan muncul di sini. Publikasi selalu merupakan tindakan eksplisit reviewer."
              : tab === "attention"
                ? "Semua job berada dalam keadaan sehat."
                : "Tidak ada dokumen pada status ini."
          }
        />
      ) : (
        <>
          <div className="hidden overflow-hidden rounded-xl border bg-card shadow-sm lg:block">
            <table className="w-full text-sm">
              <caption className="sr-only">
                Dokumen pada antrean, urut berdasarkan pembaruan terakhir.
              </caption>
              <thead className="border-b bg-muted/40 text-left text-xs text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Dokumen
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Tahap
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Durasi
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Status
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Aksi
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {state.data.documents.map((doc) => (
                  <QueueRow
                    key={doc.id}
                    doc={doc}
                    unitName={unitNames.get(doc.education_unit_id)}
                    canReprocess={
                      hasKnowledgeUnitPermission(
                        roles,
                        "knowledge.create",
                        doc.education_unit_id,
                      ) &&
                      ["failed", "pending_review", "approved"].includes(
                        doc.latest_version.status,
                      ) &&
                      !isNonReprocessableFailureCode(
                        doc.latest_version.failure_code,
                      )
                    }
                    canReview={
                      hasKnowledgeUnitPermission(
                        roles,
                        "knowledge.review",
                        doc.education_unit_id,
                      ) &&
                      ["pending_review", "approved"].includes(
                        doc.latest_version.status,
                      )
                    }
                    busy={busyId === doc.id}
                    onReprocess={() => void reprocess(doc)}
                  />
                ))}
              </tbody>
            </table>
          </div>

          <ul className="space-y-3 lg:hidden">
            {state.data.documents.map((doc) => (
              <li
                key={doc.id}
                className="rounded-xl border bg-card p-4 shadow-sm"
              >
                <QueueCard
                  doc={doc}
                  unitName={unitNames.get(doc.education_unit_id)}
                  canReprocess={
                    hasKnowledgeUnitPermission(
                      roles,
                      "knowledge.create",
                      doc.education_unit_id,
                    ) &&
                    ["failed", "pending_review", "approved"].includes(
                      doc.latest_version.status,
                    ) &&
                    !isNonReprocessableFailureCode(
                      doc.latest_version.failure_code,
                    )
                  }
                  canReview={
                    hasKnowledgeUnitPermission(
                      roles,
                      "knowledge.review",
                      doc.education_unit_id,
                    ) &&
                    ["pending_review", "approved"].includes(
                      doc.latest_version.status,
                    )
                  }
                  busy={busyId === doc.id}
                  success={doneId === doc.id}
                  onReprocess={() => void reprocess(doc)}
                />
              </li>
            ))}
          </ul>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-xs text-muted-foreground">
              Menampilkan{" "}
              {state.data.pagination.total === 0
                ? 0
                : state.data.pagination.offset + 1}{" "}
              –{" "}
              {Math.min(
                state.data.pagination.offset + state.data.pagination.limit,
                state.data.pagination.total,
              )}{" "}
              dari {state.data.pagination.total} dokumen
            </p>
            <nav aria-label="Halaman antrean" className="flex gap-2">
              <Button
                variant="outline"
                className="h-11 min-w-11"
                disabled={page <= 1}
                onClick={() =>
                  setOffset(offset - PAGE_SIZE > 0 ? offset - PAGE_SIZE : 0)
                }
              >
                <ChevronLeft aria-hidden />
                Sebelumnya
              </Button>
              <Button
                variant="outline"
                className="h-11 min-w-11"
                disabled={
                  state.data.pagination.offset + state.data.pagination.limit >=
                  state.data.pagination.total
                }
                onClick={() => setOffset(offset + PAGE_SIZE)}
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

function jobLine(doc: KnowledgeDocumentSummary): string {
  const job = doc.latest_version.latest_job;
  if (!job) return "Tidak ada job aktif";
  return `${jobStateLabel(job.state)} · ${job.attempts}/${job.max_attempts} percobaan · ${ageLabel(
    job.age_seconds,
  )}`;
}

function QueueRow({
  doc,
  unitName,
  canReprocess,
  canReview,
  busy,
  success,
  onReprocess,
}: {
  doc: KnowledgeDocumentSummary;
  unitName?: string;
  canReprocess: boolean;
  canReview: boolean;
  busy: boolean;
  success?: boolean;
  onReprocess: () => void;
}) {
  return (
    <tr className="align-top hover:bg-muted/30">
      <td className="px-4 py-3">
        <Link
          href={`/knowledge/${doc.id}`}
          className="font-medium underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {doc.title}
        </Link>
        <p className="mt-1 text-xs text-muted-foreground">
          {versionFileMeta(
            doc.latest_version.original_filename,
            doc.latest_version.mime_type,
            doc.latest_version.size_bytes,
            doc.latest_version.version_number,
          )}
        </p>
        <p className="text-xs text-muted-foreground">
          {unitName ?? "Unit tidak tersedia"}
        </p>
      </td>
      <td className="px-4 py-3 text-xs text-muted-foreground">
        {jobLine(doc)}
      </td>
      <td className="px-4 py-3 text-xs text-muted-foreground">
        {formatDateTime(doc.latest_version.latest_job?.updated_at)}
      </td>
      <td className="px-4 py-3">
        <div className="flex flex-wrap gap-1.5">
          <StatusBadge
            status={doc.latest_version.status}
            decision={doc.latest_review_decision}
          />
          {doc.latest_version.latest_job?.attention ? (
            <span className="inline-flex items-center gap-1 text-xs font-medium text-amber-700 dark:text-amber-300">
              <AlertTriangle className="size-3.5" aria-hidden />
              Perlu perhatian
            </span>
          ) : null}
        </div>
      </td>
      <td className="px-4 py-3">
        <div className="flex flex-wrap gap-2">
          <Link
            href={`/knowledge/${doc.id}`}
            className={cn(
              buttonVariants({ variant: "outline", size: "sm" }),
              "h-11 min-w-11",
            )}
          >
            Detail
          </Link>
          {canReview ? (
            <Link
              href={`/knowledge/${doc.id}/versions/${doc.latest_version.id}`}
              className={cn(
                buttonVariants({ variant: "default", size: "sm" }),
                "h-11 min-w-11",
              )}
            >
              Tinjau
            </Link>
          ) : canReprocess ? (
            <Button
              variant="outline"
              size="sm"
              className="h-11 min-w-11"
              onClick={onReprocess}
              disabled={busy}
              loading={busy}
              success={success}
              loadingText="Memproses..."
              successText="Diterima"
            >
              <RefreshCw aria-hidden />
              Proses ulang
            </Button>
          ) : null}
        </div>
      </td>
    </tr>
  );
}

function QueueCard({
  doc,
  unitName,
  canReprocess,
  canReview,
  busy,
  success,
  onReprocess,
}: {
  doc: KnowledgeDocumentSummary;
  unitName?: string;
  canReprocess: boolean;
  canReview: boolean;
  busy: boolean;
  success?: boolean;
  onReprocess: () => void;
}) {
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <Link
          href={`/knowledge/${doc.id}`}
          className="text-sm font-semibold underline-offset-4 hover:underline"
        >
          {doc.title}
        </Link>
        <StatusBadge
          status={doc.latest_version.status}
          decision={doc.latest_review_decision}
        />
      </div>
      <p className="text-xs text-muted-foreground">
        {versionFileMeta(
          doc.latest_version.original_filename,
          doc.latest_version.mime_type,
          doc.latest_version.size_bytes,
          doc.latest_version.version_number,
        )}
      </p>
      <p className="text-xs text-muted-foreground">
        {unitName ?? "Unit tidak tersedia"} · {jobLine(doc)}
      </p>
      {doc.latest_version.latest_job?.attention ? (
        <p className="inline-flex items-center gap-1 text-xs font-medium text-amber-700 dark:text-amber-300">
          <AlertTriangle className="size-3.5" aria-hidden />
          Perlu perhatian
        </p>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Link
          href={`/knowledge/${doc.id}`}
          className={cn(
            buttonVariants({ variant: "outline", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          Detail
        </Link>
        {canReview ? (
          <Link
            href={`/knowledge/${doc.id}/versions/${doc.latest_version.id}`}
            className={cn(
              buttonVariants({ variant: "default", size: "sm" }),
              "h-11 min-w-11",
            )}
          >
            Tinjau
          </Link>
        ) : canReprocess ? (
          <Button
            variant="outline"
            size="sm"
            className="h-11 min-w-11"
            onClick={onReprocess}
            disabled={busy}
            loading={busy}
            success={success}
            loadingText="Memproses..."
            successText="Diterima"
          >
            <RefreshCw aria-hidden />
            Proses ulang
          </Button>
        ) : null}
      </div>
    </div>
  );
}
