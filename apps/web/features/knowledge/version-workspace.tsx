"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import {
  ArrowLeft,
  Check,
  Download,
  FileText,
  History,
  Pencil,
  RefreshCw,
  ShieldCheck,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import { ApiError } from "@/lib/api/client.ts";
import {
  downloadSource,
  getDocument,
  getExtraction,
  getIntakePolicy,
  getVersion,
  hasKnowledgeUnitPermission,
  knowledgeExtractionEditable,
  publishVersion,
  reprocessVersion,
  reviewVersion,
  updateExtraction,
  type KnowledgeDocumentDetail,
  type KnowledgeExtractionPreview,
  type KnowledgeRoleScope,
  type KnowledgeVersionDetail,
} from "@/lib/api/knowledge.ts";
import {
  failureCopy,
  formatDateTime,
  formatValidity,
  isNonReprocessableFailureCode,
  jobStateLabel,
  knowledgeErrorCopy,
  reviewDecisionLabel,
  shortHash,
  versionMediaFileMeta,
  versionStatusLabel,
} from "./format.ts";
import {
  ExtractionProvenance,
  FailureRecovery,
  MediaMetadataSummary,
  PAGE_MARKER_HELPER,
  ProcessingState,
  SourcePreviewCard,
} from "./media-ui.tsx";
import {
  extractionMedia,
  extractionOcr,
  normalizeIntakePolicy,
  versionIsImage,
  versionIsMedia,
  versionIsPdf,
  versionUsesOcr,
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

type WorkspaceData = {
  doc: KnowledgeDocumentDetail;
  version: KnowledgeVersionDetail;
  preview: KnowledgeExtractionPreview | null;
  previewError: unknown;
};

export function VersionWorkspace({
  documentId,
  versionId,
  roles,
  userId,
}: {
  documentId: string;
  versionId: string;
  roles: KnowledgeRoleScope[];
  userId: string;
}) {
  const { state: policyState } = useAsync("intake-policy", getIntakePolicy);
  const { state, reload } = useAsync(
    `workspace:${documentId}:${versionId}`,
    async (): Promise<WorkspaceData> => {
      const [doc, version] = await Promise.all([
        getDocument(documentId),
        getVersion(documentId, versionId),
      ]);
      let preview: KnowledgeExtractionPreview | null = null;
      let previewError: unknown = null;
      if ((version.extraction_char_count ?? 0) > 0) {
        try {
          preview = await getExtraction(documentId, versionId);
        } catch (error) {
          previewError = error;
        }
      }
      return { doc, version, preview, previewError };
    },
  );

  const [tab, setTab] = useState<"text" | "source">("text");
  const [editMode, setEditMode] = useState(false);
  const [editText, setEditText] = useState("");
  const [editReason, setEditReason] = useState("");
  const [editError, setEditError] = useState<string | null>(null);
  const [decision, setDecision] = useState<"approve" | "changes" | null>(null);
  const [reviewNotes, setReviewNotes] = useState("");
  const [checkedSource, setCheckedSource] = useState(false);
  const [checkedMetadata, setCheckedMetadata] = useState(false);
  const [publishOpen, setPublishOpen] = useState(false);
  const [publishChecked, setPublishChecked] = useState(false);
  const [reprocessOpen, setReprocessOpen] = useState(false);
  const [publishedVersion, setPublishedVersion] = useState<string | null>(null);
  type WorkspaceAction = "edit" | "save" | "approve" | "changes" | "publish" | "reprocess";
  const [busyAction, setBusyAction] = useState<WorkspaceAction | null>(null);
  const [doneAction, setDoneAction] = useState<WorkspaceAction | null>(null);
  const busy = busyAction !== null;
  const [toast, setToast] = useState<{
    message: string;
    tone: "success" | "warning" | "danger";
  } | null>(null);
  const [conflict, setConflict] = useState<string | null>(null);
  const successRef = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    if (!publishedVersion) return;
    successRef.current?.focus();
  }, [publishedVersion]);

  if (state.status === "loading") {
    return <LoadingPanel label="Memuat versi dan ekstraksi…" />;
  }
  if (state.status === "error") {
    return (
      <ErrorPanel
        title="Versi tidak dapat dimuat"
        message={knowledgeErrorCopy(state.error)}
        onRetry={reload}
        backHref={`/knowledge/${documentId}`}
      />
    );
  }

  const { doc, version, preview, previewError } = state.data;
  const normalizedPolicy =
    policyState.status === "ready"
      ? normalizeIntakePolicy(policyState.data)
      : null;
  const ocrPageTimeoutMs = normalizedPolicy?.ocr_page_timeout_ms;
  const ocrPageTimeoutSeconds =
    typeof ocrPageTimeoutMs === "number" &&
    Number.isInteger(ocrPageTimeoutMs) &&
    ocrPageTimeoutMs >= 1000
      ? Math.round(ocrPageTimeoutMs / 1000)
      : undefined;
  const unitId = doc.education_unit_id;
  const canReview = hasKnowledgeUnitPermission(roles, "knowledge.review", unitId);
  const canPublish = hasKnowledgeUnitPermission(
    roles,
    "knowledge.publish",
    unitId,
  );
  const canCreate = hasKnowledgeUnitPermission(
    roles,
    "knowledge.create",
    unitId,
  );
  const selfReview = version.created_by === userId;
  const isPending = version.status === "pending_review";
  const isApproved = version.status === "approved";
  const isFailed = version.status === "failed";
  const canEditExtraction =
    canReview && knowledgeExtractionEditable(version.status);
  const canReprocess =
    canCreate &&
    ["failed", "pending_review", "approved"].includes(version.status) &&
    !isNonReprocessableFailureCode(version.failure_code);
  const activeID = doc.published_version?.id;
  const warnings = version.extraction_metadata.warnings;
  const label = versionStatusLabel(version.status, version.last_review?.decision);
  const media = extractionMedia(version.extraction_metadata);
  const ocr = extractionOcr(version.extraction_metadata);
  const isMediaVersion = versionIsMedia(version);
  const isImageSource = versionIsImage(version);
  const isPdfSource = versionIsPdf(version);
  const usesOcr = versionUsesOcr(version);
  const isProcessing = version.status === "processing";
  const processingPhase = isImageSource
    ? "extracting-image"
    : isPdfSource
      ? "extracting-pdf"
      : "checking";
  const reprocessDescription = isMediaVersion || usesOcr
    ? "Koreksi manual dibuang dan versi kembali Diproses. OCR dijalankan ulang."
    : "Koreksi manual dibuang dan versi kembali Diproses.";

  function mutationError(error: unknown) {
    setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
    if (error instanceof ApiError && error.status === 409) {
      const details = error.details;
      const currentRevision =
        typeof details?.current_revision === "number"
          ? details.current_revision
          : undefined;
      const currentStatus =
        typeof details?.current_status === "string"
          ? details.current_status
          : undefined;
      setConflict(
        `Server menolak konflik 409. Revisi saat ini ${
          currentRevision ?? "tidak diketahui"
        }${currentStatus ? ` (${currentStatus})` : ""}. Tidak ada status yang diterapkan dan konten aktif tidak berubah.`,
      );
      reload();
    }
  }

  async function enterEdit() {
    setBusyAction("edit");
    setEditError(null);
    try {
      let text = "";
      let offset = 0;
      for (let index = 0; index < 20; index += 1) {
        const chunk = await getExtraction(documentId, versionId, {
          offset,
          limit: 200_000,
        });
        text += chunk.text;
        if (!chunk.has_more || chunk.next_offset === null) break;
        offset = chunk.next_offset;
      }
      setEditText(text);
      setEditMode(true);
    } catch (error) {
      setEditError(knowledgeErrorCopy(error));
    } finally {
      setBusyAction(null);
    }
  }

  async function saveCorrection() {
    setEditError(null);
    if (editReason.trim().length < 3) {
      setEditError("Masukkan alasan koreksi antara 3 dan 500 karakter.");
      return;
    }
    const bytes = new TextEncoder().encode(editText).length;
    if (editText.length === 0) {
      setEditError("Teks ekstraksi tidak boleh kosong.");
      return;
    }
    if (bytes > 5 * 1024 * 1024) {
      setEditError("Ekstraksi melebihi 5 MiB.");
      return;
    }
    setBusyAction("save");
    try {
      await updateExtraction(documentId, versionId, {
        expected_revision: version.revision,
        text: editText,
        reason: editReason.trim(),
      });
      setEditMode(false);
      setEditReason("");
      setToast({
        message:
          "Koreksi tersimpan. Revisi baru dibuat pada satu ekstraksi aktif; audit menyimpan hash sebelum dan sesudah.",
        tone: "success",
      });
      setDoneAction("save");
      window.setTimeout(() => setDoneAction(null), 900);
      reload();
    } catch (error) {
      mutationError(error);
    } finally {
      setBusyAction(null);
    }
  }

  async function submitReview(kind: "approve" | "changes") {
    if (kind === "approve" && (!checkedSource || !checkedMetadata)) return;
    if (kind === "changes" && reviewNotes.trim().length < 3) {
      setToast({
        message: "Masukkan alasan koreksi antara 3 dan 500 karakter.",
        tone: "danger",
      });
      return;
    }
    setBusyAction(kind);
    try {
      await reviewVersion(documentId, versionId, {
        expected_revision: version.revision,
        decision: kind === "approve" ? "approved" : "changes_requested",
        notes: reviewNotes.trim() || undefined,
      });
      setDecision(null);
      setReviewNotes("");
      setCheckedSource(false);
      setCheckedMetadata(false);
      setToast({
        message:
          kind === "approve"
            ? "Persetujuan tercatat. Publikasi adalah tindakan terpisah."
            : "Permintaan koreksi dikirim. Status kembali ke pengunggah.",
        tone: "success",
      });
      setDoneAction(kind);
      window.setTimeout(() => setDoneAction(null), 900);
      reload();
    } catch (error) {
      setDecision(null);
      mutationError(error);
    } finally {
      setBusyAction(null);
    }
  }

  async function publish() {
    if (!publishChecked) return;
    setBusyAction("publish");
    try {
      const result = await publishVersion(documentId, versionId, {
        expected_revision: version.revision,
      });
      setPublishOpen(false);
      setPublishChecked(false);
      setPublishedVersion(String(result.version.version_number));
      setToast({
        message: `Versi ${result.version.version_number} telah dipublikasikan.`,
        tone: "success",
      });
      setDoneAction("publish");
      window.setTimeout(() => setDoneAction(null), 900);
      reload();
    } catch (error) {
      setPublishOpen(false);
      mutationError(error);
    } finally {
      setBusyAction(null);
    }
  }

  async function reprocess() {
    setBusyAction("reprocess");
    try {
      const result = await reprocessVersion(
        documentId,
        versionId,
        version.revision,
      );
      setReprocessOpen(false);
      setToast({
        message: result.discarded_manual_edit
          ? "Proses ulang diterima. Koreksi manual dibuang dan versi kembali Diproses."
          : "Proses ulang diterima. Versi kembali Diproses.",
        tone: "success",
      });
      setDoneAction("reprocess");
      window.setTimeout(() => setDoneAction(null), 900);
      reload();
    } catch (error) {
      setReprocessOpen(false);
      mutationError(error);
    } finally {
      setBusyAction(null);
    }
  }

  function download() {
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

  return (
    <div className="space-y-6 pb-28 sm:pb-0">
      <div className="flex flex-wrap items-center gap-2">
        <Link
          href={`/knowledge/${doc.id}`}
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          <ArrowLeft aria-hidden />
          Kembali ke detail
        </Link>
        <Link
          href={`/knowledge/${doc.id}/versions`}
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            "h-11 min-w-11",
          )}
        >
          <History aria-hidden />
          Riwayat versi
        </Link>
      </div>

      <PageHeader
        title={doc.title}
        description={`Versi ${version.version_number} · ${label}`}
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              className="h-11 min-w-11"
              onClick={download}
            >
              <Download aria-hidden />
              Unduh sumber
            </Button>
            {canReprocess ? (
              <Button
                variant="outline"
                size="sm"
                className="h-11 min-w-11"
                onClick={() => setReprocessOpen(true)}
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
            {canPublish && isApproved ? (
              <Button
                size="sm"
                className="h-11 min-w-11"
                onClick={() => setPublishOpen(true)}
                disabled={busy}
              >
                Publikasikan
              </Button>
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

      {publishedVersion ? (
        <SectionCard title="Publikasi berhasil">
          <h2
            ref={successRef}
            tabIndex={-1}
            role="status"
            className="text-2xl font-semibold outline-none"
          >
            Versi {publishedVersion} telah dipublikasikan
          </h2>
          <p className="mt-2 text-sm text-muted-foreground">
            Versi ini sekarang menjadi sumber jawaban AI untuk unit ini. Versi
            sebelumnya tetap tersedia sebagai Digantikan beserta berkas sumber
            dan audit.
          </p>
          <div className="mt-4 flex flex-wrap gap-2">
            <Link
              href={`/knowledge/${doc.id}`}
              className={cn(
                buttonVariants({ variant: "default" }),
                "h-11 min-w-11",
              )}
            >
              Lihat dokumen
            </Link>
            <Link
              href="/knowledge"
              className={cn(
                buttonVariants({ variant: "outline" }),
                "h-11 min-w-11",
              )}
            >
              Kembali ke daftar
            </Link>
          </div>
        </SectionCard>
      ) : null}

      {conflict ? (
        <AlertBox
          tone="warning"
          title="Data telah berubah"
          action={
            <Button
              variant="outline"
              className="h-11 min-w-11"
              onClick={() => {
                setConflict(null);
                reload();
              }}
            >
              Muat ulang versi terbaru
            </Button>
          }
        >
          {conflict} Periksa diff koreksi lalu buat keputusan baru.
        </AlertBox>
      ) : null}

      <div className="flex flex-wrap items-center gap-2">
        <StatusBadge
          status={version.status}
          decision={version.last_review?.decision}
          label={label}
        />
        {version.id === activeID ? (
          <span className="text-sm font-medium text-emerald-700 dark:text-emerald-300">
            Konten aktif
          </span>
        ) : (
          <span className="text-sm text-muted-foreground">
            Versi kerja · bukan konten aktif
          </span>
        )}
        {selfReview && canReview && isPending ? (
          <span className="rounded-full border border-amber-600/30 bg-amber-500/10 px-2 py-1 text-xs font-medium text-amber-900 dark:text-amber-200">
            Pengunggah = reviewer · akan dicatat dua peran
          </span>
        ) : null}
        <span className="text-xs text-muted-foreground">
          {versionMediaFileMeta(version, media)}
        </span>
      </div>

      {isFailed ? (
        <AlertBox
          tone="danger"
          title={failureCopy(version.failure_code).title}
        >
          {failureCopy(version.failure_code).action}
        </AlertBox>
      ) : null}

      {isPending ? (
        <AlertBox tone="info" title="Keputusan eksplisit">
          Setujui hanya menyiapkan publikasi. Konten aktif tetap{" "}
          {doc.published_version
            ? `v${doc.published_version.version_number}`
            : "belum ada"}{" "}
          sampai publikasi dikonfirmasi.
        </AlertBox>
      ) : null}

      {isApproved ? (
        <AlertBox tone="info" title="Persetujuan belum mempublikasikan">
          Versi ini disetujui, tetapi belum menjadi konten aktif. Publikasi
          membutuhkan izin knowledge.publish dan konfirmasi eksplisit.
        </AlertBox>
      ) : null}

      {version.status === "published" ? (
        <AlertBox tone="success" title="Konten stabil">
          Versi ini dipakai retrieval saat ini.
        </AlertBox>
      ) : null}

      {isMediaVersion ? (
        <SectionCard title="Sumber">
          <SourcePreviewCard
            key={`${documentId}:${versionId}`}
            documentId={documentId}
            versionId={versionId}
            version={version}
            onDownload={download}
            onReprocess={
              canReprocess ? () => setReprocessOpen(true) : undefined
            }
          />
        </SectionCard>
      ) : null}

      <SectionCard
        title="Ekstraksi"
        description={`Satu ekstraksi aktif · revisi ${version.revision} · hash ${shortHash(
          version.extraction_metadata.content_sha256,
        )}`}
        actions={
          canEditExtraction && !editMode ? (
            <Button
              variant="outline"
              size="sm"
              className="h-11 min-w-11"
              onClick={() => void enterEdit()}
              disabled={(version.extraction_char_count ?? 0) === 0}
              loading={busyAction === "edit"}
              loadingText="Memuat..."
            >
              <Pencil aria-hidden />
              Edit koreksi
            </Button>
          ) : null
        }
      >
        {isProcessing ? (
          <ProcessingState
            phase={processingPhase}
            ocrPageTimeoutSeconds={ocrPageTimeoutSeconds}
          />
        ) : isFailed ? (
          <FailureRecovery
            code={version.failure_code}
            retryable={canReprocess}
            onRetry={() => setReprocessOpen(true)}
          />
        ) : (
        <div className="space-y-4">
          <div
            role="tablist"
            aria-label="Tampilan ekstraksi"
            className="flex gap-2 border-b pb-2"
          >
            <button
              type="button"
              role="tab"
              aria-selected={tab === "text"}
              onClick={() => setTab("text")}
              className={cn(
                "inline-flex h-11 items-center rounded-md px-3 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === "text" ? "bg-secondary" : "text-muted-foreground",
              )}
            >
              <FileText className="mr-1 size-4" aria-hidden />
              Teks
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "source"}
              onClick={() => setTab("source")}
              className={cn(
                "inline-flex h-11 items-center rounded-md px-3 text-sm font-medium focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === "source" ? "bg-secondary" : "text-muted-foreground",
              )}
            >
              Berkas sumber
            </button>
          </div>

          {tab === "text" ? (
            <div className="space-y-4">
              {isMediaVersion ? (
                <ExtractionProvenance
                  version={version}
                  warnings={warnings}
                  ocrPageTimeoutSeconds={ocrPageTimeoutSeconds}
                />
              ) : null}
              {isPdfSource ? (
                <p className="text-xs text-muted-foreground">
                  {PAGE_MARKER_HELPER}
                </p>
              ) : null}
              {!isMediaVersion ? (
                warnings.length > 0 ? (
                  <AlertBox
                    tone="warning"
                    title={`${warnings.length} peringatan`}
                  >
                    <ul className="list-disc space-y-1 pl-5">
                      {warnings.map((warning) => (
                        <li key={`${warning.code}-${warning.message}`}>
                          {warning.message}
                        </li>
                      ))}
                    </ul>
                  </AlertBox>
                ) : (
                  <p className="text-sm text-muted-foreground">
                    Tidak ada peringatan ekstraksi.
                  </p>
                )
              ) : null}

              {editMode ? (
                <div className="space-y-3">
                  <div className="space-y-1.5">
                    <label
                      htmlFor="extraction-text"
                      className="text-sm font-medium"
                    >
                      Teks ekstraksi <span aria-hidden>*</span>
                    </label>
                    <Textarea
                      id="extraction-text"
                      value={editText}
                      onChange={(event) => setEditText(event.target.value)}
                      rows={18}
                      className="min-h-72 font-mono text-xs"
                      data-autofocus
                    />
                    <p className="text-xs text-muted-foreground">
                      {editText.length} karakter · {formatBytesForText(editText)}{" "}
                      · satu ekstraksi aktif, revisi baru.
                    </p>
                  </div>
                  <div className="space-y-1.5">
                    <label
                      htmlFor="extraction-reason"
                      className="text-sm font-medium"
                    >
                      Alasan koreksi <span aria-hidden>*</span>
                    </label>
                    <Textarea
                      id="extraction-reason"
                      value={editReason}
                      onChange={(event) => setEditReason(event.target.value)}
                      maxLength={500}
                      rows={3}
                      aria-describedby="extraction-reason-help"
                    />
                    <p
                      id="extraction-reason-help"
                      className="text-xs text-muted-foreground"
                    >
                      {editReason.length} / 500 karakter
                    </p>
                  </div>
                  {editError ? (
                    <AlertBox tone="danger">{editError}</AlertBox>
                  ) : null}
                  <div className="flex flex-wrap gap-2">
                    <Button
                      className="h-11 min-w-11"
                      onClick={() => void saveCorrection()}
                      disabled={busy}
                      loading={busyAction === "save"}
                      success={doneAction === "save"}
                      loadingText="Menyimpan..."
                      successText="Tersimpan"
                    >
                      <Check aria-hidden />
                      Simpan koreksi
                    </Button>
                    <Button
                      variant="ghost"
                      className="h-11 min-w-11"
                      onClick={() => {
                        setEditMode(false);
                        setEditError(null);
                      }}
                    >
                      Batal
                    </Button>
                  </div>
                </div>
              ) : preview ? (
                <div className="space-y-3">
                  <pre className="max-h-[28rem] overflow-auto whitespace-pre-wrap rounded-lg border bg-muted/20 p-4 font-mono text-xs">
                    {preview.text}
                  </pre>
                  <p className="text-xs text-muted-foreground">
                    Menampilkan {preview.text.length} dari {preview.total_chars}{" "}
                    karakter. Hash {shortHash(preview.content_sha256)} · revisi{" "}
                    {preview.revision}.
                  </p>
                </div>
              ) : (
                <AlertBox tone="info" title="Ekstraksi belum tersedia">
                  {previewError
                    ? knowledgeErrorCopy(previewError)
                    : "Ekstraksi belum selesai atau kosong untuk versi ini."}
                </AlertBox>
              )}
            </div>
          ) : (
            <div className="space-y-3">
              <dl className="grid gap-4 sm:grid-cols-2">
                <MetaItem label="Berkas">{version.original_filename}</MetaItem>
                <MetaItem label="Ukuran & tipe">
                  {version.size_bytes ?? 0} byte · {version.mime_type}
                </MetaItem>
                <MetaItem label="Pengunggah">
                  {version.created_by_display_name}
                </MetaItem>
                <MetaItem label="Diunggah">
                  {formatDateTime(version.created_at)}
                </MetaItem>
              </dl>
              <Button
                variant="outline"
                className="h-11 min-w-11"
                onClick={download}
              >
                <Download aria-hidden />
                Unduh berkas sumber
              </Button>
              <p className="text-xs text-muted-foreground">
                Berkas sumber tetap tersedia selama seluruh alur tinjauan,
                termasuk setelah arsip.
              </p>
            </div>
          )}
        </div>
        )}
      </SectionCard>

      {canReview && isPending ? (
        <SectionCard
          title="Keputusan tinjauan"
          description="Persetujuan dicatat terpisah dari publikasi."
        >
          <div className="flex flex-wrap gap-2">
            <Button
              className="h-11 min-w-11"
              onClick={() => setDecision("approve")}
              disabled={busy || isProcessing || isFailed}
            >
              <ShieldCheck aria-hidden />
              Setujui
            </Button>
            <Button
              variant="outline"
              className="h-11 min-w-11"
              onClick={() => setDecision("changes")}
              disabled={busy || isProcessing || isFailed}
            >
              Minta koreksi
            </Button>
          </div>
          {usesOcr ? (
            <p className="mt-3 text-xs text-muted-foreground">
              Setujui hanya setelah memeriksa teks OCR.
            </p>
          ) : null}
          {selfReview ? (
            <p className="mt-3 text-xs text-muted-foreground">
              Reviewer dapat sama dengan pengunggah. Persetujuan tetap dicatat
              dengan aktor yang sama pada dua peran.
            </p>
          ) : null}
        </SectionCard>
      ) : null}

      <SectionCard title="Metadata versi">
        <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <MetaItem label="Status">{label}</MetaItem>
          <MetaItem label="Pengunggah">
            {version.created_by_display_name}
          </MetaItem>
          <MetaItem label="Reviewer">
            {version.reviewed_by_display_name ?? "—"}
          </MetaItem>
          <MetaItem label="Disetujui">
            {formatDateTime(version.approved_at)}
          </MetaItem>
          <MetaItem label="Dipublikasikan">
            {formatDateTime(version.published_at)}
          </MetaItem>
          <MetaItem label="Masa berlaku">
            {formatValidity(version.valid_from, version.valid_until)}
          </MetaItem>
          <MetaItem label="Tahun ajaran">
            {version.academic_year ?? "—"}
          </MetaItem>
          <MetaItem label="Bahasa">{version.language}</MetaItem>
          <MetaItem label="Job terakhir">
            {version.latest_job
              ? `${jobStateLabel(version.latest_job.state)} · ${
                  version.latest_job.attempts
                }/${version.latest_job.max_attempts}`
              : "—"}
          </MetaItem>
          <MetaItem label="Hash ekstraksi">
            <span className="font-mono text-xs">
              {shortHash(version.extraction_metadata.content_sha256)}
            </span>
          </MetaItem>
          <MetaItem label="Hash sebelumnya">
            <span className="font-mono text-xs">
              {shortHash(version.previous_extraction_sha256)}
            </span>
          </MetaItem>
          <MetaItem label="Alasan transisi terakhir">
            {version.extraction_metadata.latest_extraction_transition_reason ??
              "—"}
          </MetaItem>
          {media ? (
            <MediaMetadataSummary
              media={media}
              ocr={ocr}
              extractedLabel={versionExtractorLabel(version)}
            />
          ) : null}
          {version.version_notes ? (
            <MetaItem label="Catatan versi">{version.version_notes}</MetaItem>
          ) : null}
        </dl>
        {version.last_review ? (
          <div className="mt-4 rounded-lg border bg-muted/20 p-3 text-sm">
            <p className="flex flex-wrap items-center gap-2">
              <span className="font-medium">
                {reviewDecisionLabel(version.last_review.decision)}
              </span>
              <span>{version.last_review.reviewer_display_name}</span>
              <span className="text-muted-foreground">
                {formatDateTime(version.last_review.created_at)}
              </span>
            </p>
            {version.last_review.notes ? (
              <p className="mt-1 text-muted-foreground">
                “{version.last_review.notes}”
              </p>
            ) : null}
          </div>
        ) : null}
      </SectionCard>

      <SectionCard
        title="Riwayat tinjauan"
        description={`${version.review_count} tinjauan tercatat · terbaru lebih dahulu.`}
      >
        {version.reviews.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Belum ada tinjauan untuk versi ini.
          </p>
        ) : (
          <>
            <ol className="space-y-3">
              {version.reviews.map((review, index) => (
                <li
                  key={`${review.created_at}-${review.reviewer_id}-${index}`}
                  className="rounded-lg border bg-muted/20 p-3 text-sm"
                >
                  <p className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">
                      {reviewDecisionLabel(review.decision)}
                    </span>
                    <span>{review.reviewer_display_name}</span>
                    <span className="text-muted-foreground">
                      {formatDateTime(review.created_at)}
                    </span>
                  </p>
                  {review.notes ? (
                    <p className="mt-1 text-muted-foreground">
                      “{review.notes}”
                    </p>
                  ) : null}
                </li>
              ))}
            </ol>
            {version.review_count > version.reviews.length ? (
              <p className="mt-3 text-xs text-muted-foreground">
                Menampilkan {version.reviews.length} tinjauan terbaru dari{" "}
                {version.review_count} tinjauan.
              </p>
            ) : null}
          </>
        )}
      </SectionCard>

      <Dialog
        open={decision === "approve"}
        onClose={() => setDecision(null)}
        title={`Setujui versi ${version.version_number}?`}
        description="Persetujuan dicatat terpisah dari publikasi. Konten aktif tidak berubah sampai publikasi dikonfirmasi."
        footer={
          <>
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setDecision(null)}
            >
              Batal
            </Button>
            <Button
              className="h-11 min-w-11"
              onClick={() => void submitReview("approve")}
              disabled={!checkedSource || !checkedMetadata}
              loading={busyAction === "approve"}
              success={doneAction === "approve"}
              loadingText="Menyimpan..."
              successText="Disetujui"
            >
              Setujui v{version.version_number}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <AlertBox tone="info" title="Persetujuan belum mempublikasikan">
            Konten{" "}
            {doc.published_version
              ? `v${doc.published_version.version_number}`
              : "aktif"}{" "}
            tetap aktif. Publikasi dilakukan pada langkah berikutnya dengan
            konfirmasi eksplisit.
          </AlertBox>
          <div className="space-y-3 text-sm">
            <label className="flex items-start gap-3">
              <input
                type="checkbox"
                checked={checkedSource}
                onChange={(event) => setCheckedSource(event.target.checked)}
                className="mt-1 size-4"
                data-autofocus
              />
              Saya memeriksa ekstraksi dan berkas sumber.
            </label>
            <label className="flex items-start gap-3">
              <input
                type="checkbox"
                checked={checkedMetadata}
                onChange={(event) => setCheckedMetadata(event.target.checked)}
                className="mt-1 size-4"
              />
              Metadata dan masa berlaku sesuai tujuan dokumen.
            </label>
          </div>
          {selfReview ? (
            <p className="rounded-lg border border-amber-600/30 bg-amber-500/10 p-3 text-xs font-medium text-amber-900 dark:text-amber-200">
              Pengunggah = reviewer · akan dicatat dua peran
            </p>
          ) : null}
          <div className="space-y-1.5">
            <label htmlFor="approve-notes" className="text-sm font-medium">
              Catatan keputusan (opsional)
            </label>
            <Textarea
              id="approve-notes"
              value={reviewNotes}
              onChange={(event) => setReviewNotes(event.target.value)}
              maxLength={2000}
              rows={3}
            />
          </div>
        </div>
      </Dialog>

      <Dialog
        open={decision === "changes"}
        onClose={() => setDecision(null)}
        title="Minta koreksi"
        description="Tinjauan kembali ke pengunggah dengan alasan yang terlihat di audit."
        footer={
          <>
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setDecision(null)}
            >
              Batal
            </Button>
            <Button
              className="h-11 min-w-11"
              onClick={() => void submitReview("changes")}
              disabled={reviewNotes.trim().length < 3}
              loading={busyAction === "changes"}
              success={doneAction === "changes"}
              loadingText="Mengirim..."
              successText="Terkirim"
            >
              Kirim permintaan
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <AlertBox tone="warning" title="Status menjadi Perlu koreksi">
            Pengunggah mengunggah ulang berkas yang sudah dikoreksi atau
            memperbaiki ekstraksi bila berizin.
          </AlertBox>
          <div className="space-y-1.5">
            <label htmlFor="changes-reason" className="text-sm font-medium">
              Alasan koreksi <span aria-hidden>*</span>
            </label>
            <Textarea
              id="changes-reason"
              value={reviewNotes}
              onChange={(event) => setReviewNotes(event.target.value)}
              maxLength={500}
              rows={4}
              required
              data-autofocus
            />
            <p className="text-xs text-muted-foreground">
              {reviewNotes.length} / 500 karakter
            </p>
          </div>
        </div>
      </Dialog>

      <Dialog
        open={reprocessOpen}
        onClose={() => setReprocessOpen(false)}
        title={`Proses ulang versi ${version.version_number}?`}
        description={reprocessDescription}
        footer={
          <>
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setReprocessOpen(false)}
            >
              Batal
            </Button>
            <Button
              className="h-11 min-w-11"
              onClick={() => void reprocess()}
              disabled={busy}
            >
              <RefreshCw aria-hidden />
              Proses ulang
            </Button>
          </>
        }
      />

      <Dialog
        open={publishOpen}
        onClose={() => setPublishOpen(false)}
        title={`Publikasikan versi ${version.version_number}?`}
        description="Publikasi eksplisit mengubah konten yang dipakai retrieval."
        footer={
          <>
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setPublishOpen(false)}
            >
              Batal
            </Button>
            <Button
              className="h-11 min-w-11"
              onClick={() => void publish()}
              disabled={!publishChecked}
              loading={busyAction === "publish"}
              success={doneAction === "publish"}
              loadingText="Mempublikasikan..."
              successText="Dipublikasikan"
            >
              Publikasikan
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <AlertBox tone="warning" title="Perubahan berlaku untuk semua unit">
            v{version.version_number} langsung dipakai retrieval.{" "}
            {doc.published_version
              ? `v${doc.published_version.version_number}`
              : "Versi sebelumnya"}{" "}
            tetap tersedia sebagai Digantikan beserta berkas sumber dan audit.
          </AlertBox>
          <div className="space-y-2 text-sm">
            <p className="font-semibold">Apa yang akan berubah</p>
            <p>
              {doc.published_version
                ? `v${doc.published_version.version_number} · Dipublikasikan`
                : "Belum ada konten aktif"}{" "}
              → v{version.version_number} · Menjadi konten aktif
            </p>
            <p>
              Hash ekstraksi{" "}
              {shortHash(version.extraction_metadata.content_sha256)}
            </p>
            <p>
              Disetujui {formatDateTime(version.approved_at)} ·{" "}
              {version.reviewed_by_display_name ?? "—"}
            </p>
          </div>
          <label className="flex items-start gap-3 text-sm">
            <input
              type="checkbox"
              checked={publishChecked}
              onChange={(event) => setPublishChecked(event.target.checked)}
              className="mt-1 size-4"
              data-autofocus
            />
            Saya memahami bahwa{" "}
            {doc.published_version
              ? `v${doc.published_version.version_number}`
              : "versi sebelumnya"}{" "}
            akan digantikan oleh v{version.version_number}.
          </label>
          <p className="text-xs text-muted-foreground">
            Centang untuk mengaktifkan tombol publikasi.
          </p>
        </div>
      </Dialog>
    </div>
  );
}

function formatBytesForText(text: string): string {
  const bytes = new TextEncoder().encode(text).length;
  if (bytes < 1024) return `${bytes} byte`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toLocaleString("id-ID", {
    maximumFractionDigits: 1,
  })} MB`;
}
