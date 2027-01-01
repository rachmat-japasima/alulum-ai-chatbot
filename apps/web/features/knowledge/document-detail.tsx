"use client";

import { useState } from "react";
import Link from "next/link";
import {
  ArrowLeft,
  Download,
  FileText,
  History,
  RefreshCw,
  ShieldCheck,
  Upload,
  Archive as ArchiveIcon,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import {
  archiveDocument,
  documentNeedsAttention,
  downloadSource,
  getDocument,
  hasKnowledgeUnitPermission,
  reprocessVersion,
  workflowAttentionLabel,
  type KnowledgeRoleScope,
  type KnowledgeUnit,
  type KnowledgeVersionSummary,
} from "@/lib/api/knowledge.ts";
import {
  failureCopy,
  formatDate,
  formatDateTime,
  formatValidity,
  jobStateLabel,
  isNonReprocessableFailureCode,
  knowledgeErrorCopy,
  reviewDecisionLabel,
  shortHash,
  statusLabel,
  versionFileMeta,
} from "./format.ts";
import { MediaMetadataSummary } from "./media-ui.tsx";
import {
  extractionMedia,
  extractionOcr,
  versionExtractorLabel,
} from "./media-types.ts";
import {
  AlertBox,
  Dialog,
  ErrorPanel,
  LoadingPanel,
  MetaItem,
  SectionCard,
  StatusBadge,
  Toast,
  useAsync,
} from "./ui.tsx";

export function DocumentDetail({
  documentId,
  roles,
  units,
}: {
  documentId: string;
  roles: KnowledgeRoleScope[];
  units: KnowledgeUnit[];
}) {
  const { state, reload } = useAsync(`document:${documentId}`, () =>
    getDocument(documentId),
  );
  const [archiveOpen, setArchiveOpen] = useState(false);
  const [archiveReason, setArchiveReason] = useState("");
  const [busyAction, setBusyAction] = useState<"reprocess" | "archive" | null>(null);
  const [doneAction, setDoneAction] = useState<"reprocess" | "archive" | null>(null);
  const busy = busyAction !== null;
  const [toast, setToast] = useState<{
    message: string;
    tone: "success" | "warning" | "danger";
  } | null>(null);

  if (state.status === "loading") {
    return <LoadingPanel label="Memuat detail dokumen…" />;
  }
  if (state.status === "error") {
    return (
      <ErrorPanel
        title="Dokumen tidak dapat dimuat"
        message={knowledgeErrorCopy(state.error)}
        onRetry={reload}
        backHref="/knowledge"
      />
    );
  }

  const doc = state.data;
  const unitName =
    units.find((unit) => unit.id === doc.education_unit_id)?.name ??
    "Unit tidak tersedia";
  const unitId = doc.education_unit_id;
  const canCreate = hasKnowledgeUnitPermission(
    roles,
    "knowledge.create",
    unitId,
  );
  const canReview = hasKnowledgeUnitPermission(
    roles,
    "knowledge.review",
    unitId,
  );
  const canPublish = hasKnowledgeUnitPermission(
    roles,
    "knowledge.publish",
    unitId,
  );
  const archived = doc.status === "archived";
  const latest = doc.latest_version;
  const published = doc.published_version;
  const separateActive = Boolean(published && latest.id !== published.id);
  const needsCorrection =
    doc.latest_version_status === "pending_review" &&
    doc.latest_review_decision === "changes_requested";
  const canUploadVersion =
    canCreate &&
    !archived &&
    ["published", "rejected", "failed"].includes(latest.status);
  const canReprocess =
    canCreate &&
    !archived &&
    ["failed", "pending_review", "approved"].includes(latest.status) &&
    !isNonReprocessableFailureCode(latest.failure_code);
  const canReviewLatest =
    canReview && ["pending_review", "approved"].includes(latest.status);

  function download(versionId: string) {
    void (async () => {
      try {
        const result = await downloadSource(documentId, versionId);
        const url = URL.createObjectURL(result.blob);
        const anchor = window.document.createElement("a");
        anchor.href = url;
        anchor.download = result.filename;
        window.document.body.appendChild(anchor);
        anchor.click();
        anchor.remove();
        URL.revokeObjectURL(url);
      } catch (error) {
        setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
      }
    })();
  }

  async function reprocess() {
    setBusyAction("reprocess");
    setToast(null);
    try {
      const result = await reprocessVersion(documentId, latest.id, latest.revision);
      setToast({
        message: result.discarded_manual_edit
          ? "Proses ulang diterima. Koreksi manual dibuang dan versi kerja kembali Diproses."
          : "Proses ulang diterima. Versi kerja kembali Diproses.",
        tone: "success",
      });
      reload();
      setDoneAction("reprocess");
      window.setTimeout(() => setDoneAction(null), 900);
    } catch (error) {
      setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
      reload();
    } finally {
      setBusyAction(null);
    }
  }

  async function archive() {
    if (archiveReason.trim().length < 3) {
      setToast({
        message: "Masukkan alasan arsip antara 3 dan 500 karakter.",
        tone: "danger",
      });
      return;
    }
    setBusyAction("archive");
    setToast(null);
    try {
      await archiveDocument(documentId, {
        expected_revision: doc.revision,
        reason: archiveReason.trim(),
      });
      setArchiveOpen(false);
      setArchiveReason("");
      setToast({
        message: "Dokumen diarsipkan. Berkas sumber tetap tersedia.",
        tone: "success",
      });
      reload();
      setDoneAction("archive");
      window.setTimeout(() => setDoneAction(null), 900);
    } catch (error) {
      setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
      reload();
    } finally {
      setBusyAction(null);
    }
  }

  return (
    <div className="space-y-6 pb-24 sm:pb-0">
      <div className="flex flex-wrap items-center gap-2">
        <Link
          href="/knowledge"
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          <ArrowLeft aria-hidden />
          Kembali ke daftar
        </Link>
      </div>

      <PageHeader
        title={doc.title}
        description={`${unitName} · ${doc.category} · ${doc.version_count} versi`}
        actions={
          <>
            <Link
              href={`/knowledge/${doc.id}/versions`}
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-11 min-w-11",
              )}
            >
              <History aria-hidden />
              Riwayat versi
            </Link>
            <Button
              variant="outline"
              size="sm"
              className="h-11 min-w-11"
              onClick={() => download(latest.id)}
            >
              <Download aria-hidden />
              Unduh sumber
            </Button>
            {canUploadVersion ? (
              <Link
                href={`/knowledge/upload?document=${doc.id}`}
                className={cn(
                  buttonVariants({ variant: "default", size: "sm" }),
                  "h-11 min-w-11",
                )}
              >
                <Upload aria-hidden />
                Unggah versi baru
              </Link>
            ) : null}
          </>
        }
      />

      {toast ? (
        <Toast
          message={toast.message}
          tone={toast.tone}
          onClose={() => setToast(null)}
        />
      ) : null}

      <div className="flex flex-wrap items-center gap-2">
        {needsCorrection && doc.latest_version_status === doc.status ? null : (
          <StatusBadge status={doc.status} />
        )}
        {doc.latest_version_status !== doc.status || needsCorrection ? (
          <StatusBadge
            status={doc.latest_version_status}
            decision={doc.latest_review_decision}
          />
        ) : null}
        {documentNeedsAttention(doc) ? (
          <span className="text-sm font-medium text-amber-700 dark:text-amber-300">
            {workflowAttentionLabel(doc)}
          </span>
        ) : null}
      </div>

      {archived ? (
        <AlertBox tone="info" title="Dokumen diarsipkan">
          Versi ini diarsipkan {formatDateTime(doc.archived_at)}. Alasan:{" "}
          {doc.archive_reason ?? "—"}. Berkas sumber, ekstraksi, hash, dan
          riwayat keputusan tetap dapat diunduh oleh pengguna berizin.
        </AlertBox>
      ) : separateActive ? (
        <AlertBox tone="warning" title="Konten aktif tetap aman">
          Versi {published?.version_number} yang sudah terbit tetap dipakai
          retrieval. Versi kerja {latest.version_number} berstatus{" "}
          {statusLabel(latest.status)} dan tidak mengubah konten aktif.
        </AlertBox>
      ) : doc.status === "approved" ? (
        <AlertBox tone="info" title="Persetujuan belum mempublikasikan">
          Versi {latest.version_number} disetujui, tetapi belum dipublikasikan.
          Publikasi membutuhkan izin knowledge.publish dan konfirmasi eksplisit.
        </AlertBox>
      ) : doc.status === "published" ? (
        <AlertBox tone="success" title="Konten stabil">
          Versi {latest.version_number} adalah konten aktif untuk unit ini.
        </AlertBox>
      ) : doc.status === "failed" ? (
        <AlertBox
          tone="danger"
          title={failureCopy(doc.latest_version.failure_code).title}
        >
          {failureCopy(doc.latest_version.failure_code).action}
        </AlertBox>
      ) : null}

      {separateActive && published ? (
        <SectionCard
          title="Konten aktif"
          description="Versi yang dipakai retrieval saat ini."
          actions={
            <Link
              href={`/knowledge/${doc.id}/versions/${published.id}`}
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-11 min-w-11",
              )}
            >
              Lihat ekstraksi
            </Link>
          }
        >
          <VersionSummaryPanel
            version={published}
            onDownload={() => download(published.id)}
            active
          />
        </SectionCard>
      ) : null}

      <SectionCard
        title="Versi kerja"
        description="Status alur kerja terbaru dokumen."
        actions={
          <>
            {canReviewLatest ? (
              <Link
                href={`/knowledge/${doc.id}/versions/${latest.id}`}
                className={cn(
                  buttonVariants({ variant: "default", size: "sm" }),
                  "h-11 min-w-11",
                )}
              >
                <ShieldCheck aria-hidden />
                Tinjau ekstraksi
              </Link>
            ) : (
              <Link
                href={`/knowledge/${doc.id}/versions/${latest.id}`}
                className={cn(
                  buttonVariants({ variant: "outline", size: "sm" }),
                  "h-11 min-w-11",
                )}
              >
                Lihat ekstraksi
              </Link>
            )}
            {canReprocess ? (
              <Button
                variant="outline"
                size="sm"
                className="h-11 min-w-11"
                onClick={() => void reprocess()}
                disabled={busy}
                loading={busyAction === "reprocess"}
                success={doneAction === "reprocess"}
                loadingText="Memproses..."
                successText="Diterima"
              >
                <RefreshCw aria-hidden />
                Proses ulang
              </Button>
            ) : null}
          </>
        }
      >
        <VersionSummaryPanel
          version={latest}
          onDownload={() => download(latest.id)}
          active={latest.id === published?.id}
        />
      </SectionCard>

      <SectionCard title="Metadata dokumen">
        <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <MetaItem label="Unit">{unitName}</MetaItem>
          <MetaItem label="Kategori">{doc.category}</MetaItem>
          <MetaItem label="Versi">{doc.version_count} versi</MetaItem>
          <MetaItem label="Tahun ajaran">{latest.academic_year ?? "—"}</MetaItem>
          <MetaItem label="Bahasa">{latest.language}</MetaItem>
          <MetaItem label="Masa berlaku">
            {formatValidity(latest.valid_from, latest.valid_until)}
          </MetaItem>
          <MetaItem label="Ekstraksi">
            {latest.extraction_char_count ?? 0} karakter ·{" "}
            {latest.extraction_byte_count ?? 0} byte
          </MetaItem>
          {extractionMedia(doc.latest_extraction_metadata) ? (
            <MediaMetadataSummary
              media={extractionMedia(doc.latest_extraction_metadata)!}
              ocr={extractionOcr(doc.latest_extraction_metadata)}
              extractedLabel={versionExtractorLabel({
                mime_type: latest.mime_type,
                original_filename: latest.original_filename,
                extraction_metadata: doc.latest_extraction_metadata,
              })}
            />
          ) : null}
          <MetaItem label="Hash ekstraksi">
            <span className="font-mono text-xs">
              {shortHash(doc.latest_extraction_metadata.content_sha256)}
            </span>
          </MetaItem>
          <MetaItem label="Pengunggah versi kerja">
            {latest.created_by_display_name}
          </MetaItem>
          <MetaItem label="Reviewer terakhir">
            {latest.reviewed_by_display_name ?? "—"}
          </MetaItem>
          <MetaItem label="Dipublikasikan oleh">
            {latest.published_by_display_name ?? "—"}
          </MetaItem>
          <MetaItem label="Terakhir diperbarui">
            {formatDateTime(doc.updated_at)}
          </MetaItem>
        </dl>
      </SectionCard>

      {doc.latest_review ? (
        <SectionCard title="Riwayat keputusan terakhir">
          <div className="space-y-2 text-sm">
            <p className="flex flex-wrap items-center gap-2">
              <StatusBadge
                status={doc.latest_version.status}
                decision={doc.latest_review.decision}
                label={reviewDecisionLabel(doc.latest_review.decision)}
              />
              <span className="font-medium">
                {doc.latest_review.reviewer_display_name}
              </span>
              <span className="text-muted-foreground">
                {formatDateTime(doc.latest_review.created_at)}
              </span>
            </p>
            {doc.latest_review.notes ? (
              <p className="rounded-lg border bg-muted/20 p-3 text-muted-foreground">
                “{doc.latest_review.notes}”
              </p>
            ) : null}
          </div>
        </SectionCard>
      ) : null}

      {!archived && canPublish ? (
        <SectionCard
          title="Arsipkan dokumen"
          description="Arsip menghentikan penggunaan versi ini untuk jawaban AI. Berkas sumber tetap disimpan."
        >
          <Button
            variant="destructive"
            className="h-11 min-w-11"
            onClick={() => setArchiveOpen(true)}
          >
            <ArchiveIcon aria-hidden />
            Arsipkan dokumen
          </Button>
        </SectionCard>
      ) : null}

      <Dialog
        open={archiveOpen}
        onClose={() => setArchiveOpen(false)}
        title={`Arsipkan versi ${latest.version_number}?`}
        description="Arsip menghentikan penggunaan versi ini untuk jawaban AI. Berkas asli, ekstraksi, hash, dan riwayat keputusan tetap dapat diunduh."
        destructive
        footer={
          <>
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setArchiveOpen(false)}
            >
              Batal
            </Button>
            <Button
              variant="destructive"
              className="h-11 min-w-11"
              onClick={() => void archive()}
              disabled={archiveReason.trim().length < 3}
              loading={busyAction === "archive"}
              success={doneAction === "archive"}
              loadingText="Mengarsipkan..."
              successText="Diarsipkan"
            >
              Arsipkan
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <AlertBox tone="info" title="Izin knowledge.publish terverifikasi">
            Dokumen digantikan kebijakan baru. Tidak ada versi pengganti yang
            dipilih.
          </AlertBox>
          <div className="space-y-1.5">
            <label htmlFor="archive-reason" className="text-sm font-medium">
              Alasan arsip <span aria-hidden>*</span>
            </label>
            <Textarea
              id="archive-reason"
              value={archiveReason}
              onChange={(event) => setArchiveReason(event.target.value)}
              maxLength={500}
              rows={3}
              required
              aria-describedby="archive-reason-help"
              data-autofocus
            />
            <p id="archive-reason-help" className="text-xs text-muted-foreground">
              {archiveReason.length} / 500 karakter
            </p>
          </div>
        </div>
      </Dialog>
    </div>
  );
}

function VersionSummaryPanel({
  version,
  onDownload,
  active,
}: {
  version: KnowledgeVersionSummary;
  onDownload: () => void;
  active: boolean;
}) {
  const failure = failureCopy(version.failure_code);
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <StatusBadge status={version.status} />
        {active ? (
          <span className="text-xs font-medium text-emerald-700 dark:text-emerald-300">
            Dipakai retrieval
          </span>
        ) : null}
        <span className="text-xs text-muted-foreground">
          {versionFileMeta(
            version.original_filename,
            version.mime_type,
            version.size_bytes,
            version.version_number,
          )}
        </span>
      </div>

      {version.status === "failed" ? (
        <AlertBox tone="danger" title={failure.title}>
          {failure.action}
          {version.latest_job ? (
            <span className="mt-1 block text-xs">
              Percobaan {version.latest_job.attempts} dari{" "}
              {version.latest_job.max_attempts} ·{" "}
              {formatDateTime(version.latest_job.updated_at)}
            </span>
          ) : null}
        </AlertBox>
      ) : null}

      <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <MetaItem label="Berkas">
          <span className="inline-flex items-center gap-1">
            <FileText className="size-3.5 text-muted-foreground" aria-hidden />
            {version.original_filename}
          </span>
        </MetaItem>
        <MetaItem label="Ukuran & tipe">
          {version.size_bytes ?? 0} byte · {version.mime_type}
        </MetaItem>
        <MetaItem label="Status versi">{statusLabel(version.status)}</MetaItem>
        {version.version_notes ? (
          <MetaItem label="Catatan versi">{version.version_notes}</MetaItem>
        ) : null}
        <MetaItem label="Pengunggah">
          {version.created_by_display_name} ·{" "}
          {formatDateTime(version.created_at)}
        </MetaItem>
        <MetaItem label="Reviewer">
          {version.reviewed_by_display_name ?? "—"}
        </MetaItem>
        <MetaItem label="Dipublikasikan">
          {version.published_at
            ? `${formatDateTime(version.published_at)} · ${
                version.published_by_display_name ?? "—"
              }`
            : "—"}
        </MetaItem>
        <MetaItem label="Masa berlaku">
          {formatValidity(version.valid_from, version.valid_until)}
        </MetaItem>
        <MetaItem label="Ekstraksi">
          {version.extraction_char_count ?? 0} karakter ·{" "}
          {version.extraction_byte_count ?? 0} byte
        </MetaItem>
        <MetaItem label="Job terakhir">
          {version.latest_job
            ? `${jobStateLabel(version.latest_job.state)} · ${
                version.latest_job.attempts
              }/${version.latest_job.max_attempts}`
            : "—"}
        </MetaItem>
      </dl>

      <Button variant="outline" className="h-11 min-w-11" onClick={onDownload}>
        <Download aria-hidden />
        Unduh berkas sumber
      </Button>
      {version.latest_job?.attention ? (
        <p className="text-xs font-medium text-amber-700 dark:text-amber-300">
          Job ini memerlukan perhatian: {jobStateLabel(version.latest_job.state)},{" "}
          {version.latest_job.attempts}/{version.latest_job.max_attempts}{" "}
          percobaan.
        </p>
      ) : null}
      {version.superseded_at ? (
        <p className="text-xs text-muted-foreground">
          Digantikan {formatDate(version.superseded_at)}.
        </p>
      ) : null}
    </div>
  );
}
