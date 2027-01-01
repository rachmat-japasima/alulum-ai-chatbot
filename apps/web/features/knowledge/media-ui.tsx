"use client";

import { useEffect, useState, type ReactNode } from "react";
import { Download, FileText, RefreshCw } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { ApiError } from "../../lib/api/client.ts";
import type {
  KnowledgeExtractionMetadata,
  KnowledgeExtractionWarning,
  KnowledgeVersionSummary,
} from "../../lib/api/knowledge.ts";
import {
  failureCopy,
  fileFormatFromName,
  fileSizeLabel,
  formatBytes,
  formatDimensions,
  formatMegapixels,
  formatOcrEnergy,
  formatOcrEstimatedCostUsd,
  formatOcrTokenCount,
  imageDimensionError,
  IMAGE_DECODE_ERROR_COPY,
  isImageFileFormat,
  isNonReprocessableFailureCode,
  knowledgeErrorCopy,
  shortHash,
  supportedLabels,
  uploadLimitLabel,
  warningCopy,
} from "./format.ts";
import {
  extractionMedia,
  extractionOcr,
  fetchPreview,
  ocrProviderDisplayName,
  ocrServiceTierLabel,
  OCR_MODEL_DISPLAY,
  ocrProviderLabel,
  versionExtractorLabel,
  versionIsImage,
  versionIsPdf,
  type KnowledgeExtractionMedia,
} from "./media-types.ts";
import { AlertBox, MetaItem, SectionCard } from "./ui.tsx";

const INFO_CHIP =
  "border-[#1F5F8B]/30 bg-[#1F5F8B]/10 text-[#1F5F8B] dark:text-[#8CB8D6]";

export const OCR_QUALITY_WARNING =
  "Teks berasal dari OCR dan mungkin mengandung kesalahan. Periksa sebelum menyetujui.";
export const PAGE_MARKER_HELPER =
  "Penanda [Halaman N] dipertahankan agar kutipan menunjukkan halaman sumber.";
export const SOURCE_PRIVATE_CAPTION = "Hanya terlihat oleh tim Anda.";
export const PDF_NO_INLINE_COPY =
  "PDF tidak ditampilkan inline. Teks diekstrak untuk ditinjau.";
export const PDF_PAGE_COUNT_PENDING =
  "Jumlah halaman dihitung saat pemeriksaan.";
export const PDF_PREVIEW_V1_NOTE =
  "Pratinjau halaman PDF tidak tersedia di v1.";
export const IMAGE_PREVIEW_CAPTION = "Pratinjau lokal — belum diunggah.";
export const PROCESSING_CARD_TITLE = "Memproses berkas";
export const METADATA_MEDIA_NOTE =
  "Konten ini akan diproses terlebih dahulu. Anda meninjau dan menyetujui teks sebelum dipublikasikan.";

/* -------------------------------------------------------------------------- */
/* Format chips                                                               */
/* -------------------------------------------------------------------------- */

export function FormatChips({
  formats,
  maxFileBytes,
}: {
  formats: readonly Parameters<typeof supportedLabels>[0][number][];
  maxFileBytes: number;
}) {
  const labels = supportedLabels(formats);
  return (
    <div
      className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
      aria-hidden="true"
    >
      {labels.map((label) => (
        <span
          key={label}
          className="inline-flex h-6 items-center rounded-full bg-secondary px-2 text-xs font-medium text-secondary-foreground"
        >
          {label}
        </span>
      ))}
      <span>maks {uploadLimitLabel(maxFileBytes)}</span>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* File summary                                                               */
/* -------------------------------------------------------------------------- */

export type ImageDimensions = { width: number; height: number };

export function FileSummary({
  file,
  previewUrl,
  dimensions,
  validating = false,
  onRemove,
  removeLabel = "Ganti",
  className,
}: {
  file: File;
  previewUrl?: string | null;
  dimensions?: ImageDimensions | null;
  validating?: boolean;
  onRemove: () => void;
  removeLabel?: string;
  className?: string;
}) {
  const format = fileFormatFromName(file.name);
  const image = isImageFileFormat(format);
  const pdf = format === "pdf";
  const metaLine = `${(format || "BERKAS").toUpperCase()} · ${fileSizeLabel(file)}`;

  return (
    <div
      className={cn(
        "flex flex-col gap-3 rounded-lg border bg-card p-4 md:flex-row md:items-start",
        className,
      )}
    >
      {image ? (
        <div className="flex h-40 w-full shrink-0 items-center justify-center overflow-hidden rounded-md border bg-muted md:w-60">
          {validating ? (
            <div
              className="h-full w-full animate-pulse bg-muted motion-reduce:animate-none"
              role="status"
              aria-label="Memeriksa gambar"
            />
          ) : previewUrl ? (
            // eslint-disable-next-line @next/next/no-img-element -- local object URL preview
            <img
              src={previewUrl}
              alt={`Pratinjau ${file.name}`}
              className="h-full w-full object-contain"
            />
          ) : (
            <FileText
              className="size-6 text-muted-foreground"
              aria-hidden="true"
            />
          )}
        </div>
      ) : pdf ? (
        <div
          className="flex h-20 w-16 shrink-0 flex-col items-center justify-center gap-1 rounded-md border bg-muted text-muted-foreground"
          aria-hidden="true"
        >
          <FileText className="size-6" />
          <span className="text-xs font-semibold">PDF</span>
        </div>
      ) : (
        <FileText
          className="size-5 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      )}

      <div className="min-w-0 flex-1 space-y-1">
        <p className="truncate text-sm font-medium" title={file.name}>
          {file.name}
        </p>
        {validating ? (
          <div
            className="h-4 w-40 max-w-full animate-pulse rounded bg-muted motion-reduce:animate-none"
            role="status"
            aria-label="Memvalidasi berkas"
          />
        ) : (
          <p className="text-xs text-muted-foreground">{metaLine}</p>
        )}
        {image && !validating && dimensions ? (
          <p className="text-xs text-muted-foreground">
            {formatDimensions(dimensions.width, dimensions.height)} ·{" "}
            {formatMegapixels(dimensions.width, dimensions.height)}
          </p>
        ) : null}
        {image && !validating && previewUrl ? (
          <p className="text-xs text-muted-foreground">{IMAGE_PREVIEW_CAPTION}</p>
        ) : null}
        {pdf ? (
          <>
            <p className="text-xs text-muted-foreground">
              {PDF_PAGE_COUNT_PENDING}
            </p>
            <p className="text-xs text-muted-foreground">{PDF_NO_INLINE_COPY}</p>
          </>
        ) : null}
      </div>

      <Button
        variant="ghost"
        className="h-11 min-w-11 self-end md:h-9 md:min-w-9"
        onClick={onRemove}
      >
        {removeLabel}
      </Button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Image probe                                                                */
/* -------------------------------------------------------------------------- */

export type ImageProbeResult =
  | { ok: true; previewUrl: string; width: number; height: number }
  | { ok: false; error: string }
  | { ok: true; previewUrl: null; width: null; height: null };

/**
 * Best-effort local image dimension probe. Decode errors and dimension limits
 * reject before upload; an unavailable/timed-out probe lets the server remain
 * authoritative.
 */
export function probeImageFile(
  file: File,
  limits: { max_image_pixels: number; max_image_side_px: number },
  timeoutMs = 10_000,
): Promise<ImageProbeResult> {
  if (
    typeof window === "undefined" ||
    typeof Image === "undefined" ||
    typeof URL === "undefined" ||
    typeof URL.createObjectURL !== "function"
  ) {
    return Promise.resolve({
      ok: true,
      previewUrl: null,
      width: null,
      height: null,
    });
  }
  let url: string;
  try {
    url = URL.createObjectURL(file);
  } catch {
    return Promise.resolve({
      ok: true,
      previewUrl: null,
      width: null,
      height: null,
    });
  }
  return new Promise((resolve) => {
    let settled = false;
    const finish = (result: ImageProbeResult) => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      image.onload = null;
      image.onerror = null;
      if (!result.ok || result.previewUrl === null) URL.revokeObjectURL(url);
      resolve(result);
    };
    const timer = window.setTimeout(() => {
      finish({ ok: true, previewUrl: null, width: null, height: null });
    }, timeoutMs);
    const image = new Image();
    image.onload = () => {
      const width = image.naturalWidth;
      const height = image.naturalHeight;
      if (width <= 0 || height <= 0) {
        finish({ ok: false, error: IMAGE_DECODE_ERROR_COPY });
        return;
      }
      const limitError = imageDimensionError(width, height, limits);
      if (limitError) {
        finish({ ok: false, error: limitError });
        return;
      }
      finish({ ok: true, previewUrl: url, width, height });
    };
    image.onerror = () => {
      finish({ ok: false, error: IMAGE_DECODE_ERROR_COPY });
    };
    image.src = url;
  });
}

/* -------------------------------------------------------------------------- */
/* Processing state                                                           */
/* -------------------------------------------------------------------------- */

export type ProcessingPhase =
  | "checking"
  | "extracting-image"
  | "extracting-pdf";

export function processingLabel(
  phase: ProcessingPhase,
  pdfPage?: number | null,
  pdfTotal?: number | null,
): string {
  if (phase === "checking") return "Memeriksa berkas…";
  if (phase === "extracting-image") return "Mengekstrak teks dengan OCR…";
  if (pdfPage && pdfTotal) return `OCR halaman ${pdfPage} dari ${pdfTotal}…`;
  return "Membaca teks PDF…";
}

export const OCR_TIMEOUT_POLICY_NEUTRAL =
  "Batas waktu OCR mengikuti kebijakan layanan.";

export function ProcessingState({
  phase,
  pdfPage,
  pdfTotal,
  ocrPageTimeoutSeconds,
}: {
  phase: ProcessingPhase;
  pdfPage?: number | null;
  pdfTotal?: number | null;
  ocrPageTimeoutSeconds?: number;
}) {
  const label = processingLabel(phase, pdfPage, pdfTotal);
  const extracting = phase !== "checking";
  return (
    <div aria-busy="true">
      <SectionCard title={PROCESSING_CARD_TITLE}>
        <div className="space-y-4">
          <p className="text-sm font-medium" role="status" aria-live="polite">
            {label}
          </p>
          <div
            role="progressbar"
            aria-label={extracting ? "Ekstraksi teks" : "Proses unggah"}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-2.5 w-full overflow-hidden rounded-full bg-muted"
          >
            <div className="h-full w-1/3 animate-pulse rounded-full bg-primary motion-reduce:animate-none" />
          </div>
          {extracting ? (
            <p className="text-xs text-muted-foreground">
              {typeof ocrPageTimeoutSeconds === "number" &&
              Number.isInteger(ocrPageTimeoutSeconds) &&
              ocrPageTimeoutSeconds >= 1
                ? `Batas OCR ${ocrPageTimeoutSeconds} detik per halaman`
                : OCR_TIMEOUT_POLICY_NEUTRAL}
            </p>
          ) : null}
          {phase === "extracting-pdf" && pdfPage && pdfTotal ? (
            <p className="text-xs text-muted-foreground">
              Halaman {pdfPage} dari {pdfTotal}
            </p>
          ) : null}
        </div>
      </SectionCard>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Source preview card                                                        */
/* -------------------------------------------------------------------------- */

type PreviewStatus =
  | { status: "loading" }
  | { status: "ready"; url: string }
  | { status: "error"; error: unknown };

export function SourcePreviewCard({
  documentId,
  versionId,
  version,
  onDownload,
  onReprocess,
  reprocessLabel = "Proses ulang",
}: {
  documentId: string;
  versionId: string;
  version: KnowledgeVersionSummary & {
    extraction_metadata?: KnowledgeExtractionMetadata | null;
  };
  onDownload: () => void;
  onReprocess?: () => void;
  reprocessLabel?: string;
}) {
  const media = extractionMedia(version.extraction_metadata);
  const image = versionIsImage(version);
  const pdf = versionIsPdf(version);
  const [preview, setPreview] = useState<PreviewStatus>({ status: "loading" });

  useEffect(() => {
    if (!image) return;
    let active = true;
    let objectUrl: string | null = null;
    const controller = new AbortController();
    void fetchPreview(documentId, versionId, controller.signal).then(
      (result) => {
        if (!active) return;
        objectUrl = URL.createObjectURL(result.blob);
        setPreview({ status: "ready", url: objectUrl });
      },
      (error: unknown) => {
        if (!active) return;
        setPreview({ status: "error", error });
      },
    );
    return () => {
      active = false;
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  }, [documentId, versionId, image]);

  if (!image && !pdf) return null;

  if (image) {
    if (preview.status === "loading") {
      return (
        <div className="space-y-2">
          <div
            className="h-[220px] w-full animate-pulse rounded-md border bg-muted motion-reduce:animate-none md:h-60 md:w-80"
            role="status"
            aria-label="Memuat pratinjau berkas sumber"
          />
          <p className="text-xs text-muted-foreground">
            {SOURCE_PRIVATE_CAPTION}
          </p>
        </div>
      );
    }
    if (preview.status === "error") {
      const unavailable =
        preview.error instanceof ApiError &&
        preview.error.code === "PREVIEW_NOT_SUPPORTED";
      return (
        <div className="space-y-3">
          <AlertBox
            tone={unavailable ? "info" : "danger"}
            title={
              unavailable
                ? "Pratinjau tidak tersedia"
                : "Berkas sumber tidak tersedia"
            }
          >
            {knowledgeErrorCopy(preview.error)}
          </AlertBox>
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              className="h-11 min-w-11"
              onClick={onDownload}
            >
              <Download aria-hidden />
              Unduh sumber
            </Button>
            {onReprocess ? (
              <Button className="h-11 min-w-11" onClick={onReprocess}>
                <RefreshCw aria-hidden />
                {reprocessLabel}
              </Button>
            ) : null}
          </div>
        </div>
      );
    }
    return (
      <figure className="space-y-2">
        <button
          type="button"
          onClick={onDownload}
          className="block overflow-hidden rounded-md border bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
          aria-label={`Unduh berkas sumber ${version.original_filename}`}
        >
          {/* eslint-disable-next-line @next/next/no-img-element -- authenticated blob preview */}
          <img
            src={preview.url}
            alt={`Berkas sumber ${version.original_filename}`}
            className="h-[220px] w-full object-contain md:h-60 md:w-80"
          />
        </button>
        <figcaption className="text-xs text-muted-foreground">
          {SOURCE_PRIVATE_CAPTION}
        </figcaption>
        <Button variant="outline" className="h-11 min-w-11" onClick={onDownload}>
          <Download aria-hidden />
          Unduh sumber
        </Button>
      </figure>
    );
  }

  const pageSummary = media
    ? `${media.page_count} halaman: ${media.embedded_text_pages} teks, ${media.ocr_pages} OCR`
    : "—";
  return (
    <div className="space-y-3">
      <dl className="grid gap-3 sm:grid-cols-2">
        <MetaItem label="Berkas">{version.original_filename}</MetaItem>
        <MetaItem label="Ukuran">
          {fileSizeLabelBytes(version.size_bytes)}
        </MetaItem>
        <MetaItem label="Halaman">{pageSummary}</MetaItem>
        <MetaItem label="Ekstraksi">{versionExtractorLabel(version)}</MetaItem>
        <MetaItem label="Hash">
          <span className="font-mono text-xs">
            {shortHash(version.extraction_metadata?.content_sha256)}
          </span>
        </MetaItem>
      </dl>
      <p className="text-xs text-muted-foreground">{PDF_PREVIEW_V1_NOTE}</p>
      <Button variant="outline" className="h-11 min-w-11" onClick={onDownload}>
        <Download aria-hidden />
        Unduh sumber
      </Button>
    </div>
  );
}

function fileSizeLabelBytes(size: number | null): string {
  return formatBytes(size);
}

/* -------------------------------------------------------------------------- */
/* Extraction provenance                                                      */
/* -------------------------------------------------------------------------- */

export function ExtractionProvenance({
  version,
  warnings,
  ocrPageTimeoutSeconds,
}: {
  version: KnowledgeVersionSummary & {
    extraction_metadata?: KnowledgeExtractionMetadata | null;
  };
  warnings: KnowledgeExtractionWarning[];
  ocrPageTimeoutSeconds?: number;
}) {
  const image = versionIsImage(version);
  const pdf = versionIsPdf(version);
  if (!image && !pdf) return null;
  const media = extractionMedia(version.extraction_metadata);
  const ocr = extractionOcr(version.extraction_metadata);
  const extractorLabel = ocrProviderLabel(ocr) ?? versionExtractorLabel(version);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="outline" className={cn("px-2 py-1", INFO_CHIP)}>
          {extractorLabel}
        </Badge>
        {pdf && media ? (
          <Badge variant="secondary" className="px-2 py-1">
            {media.page_count} halaman
          </Badge>
        ) : null}
      </div>
      {ocr ? <AlertBox tone="warning">{OCR_QUALITY_WARNING}</AlertBox> : null}
      {warnings.length > 0 ? (
        <AlertBox tone="warning" title={`${warnings.length} peringatan`}>
          <ul className="list-disc space-y-1 pl-5">
            {warnings.map((warning) => (
              <li key={`${warning.code}-${warning.message}`}>
                {warningCopy(warning, ocrPageTimeoutSeconds)}
              </li>
            ))}
          </ul>
        </AlertBox>
      ) : null}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Failure recovery                                                           */
/* -------------------------------------------------------------------------- */

export function FailureRecovery({
  code,
  title,
  message,
  onRetry,
  onReplace,
  retryable = false,
  children,
}: {
  code: string | null;
  title?: string;
  message?: string;
  onRetry?: () => void;
  onReplace?: () => void;
  retryable?: boolean;
  children?: ReactNode;
}) {
  const copy = failureCopy(code as Parameters<typeof failureCopy>[0]);
  const canRetry = retryable && !isNonReprocessableFailureCode(code);
  return (
    <div className="space-y-3">
      <AlertBox tone="danger" title={title ?? copy.title}>
        {message ?? copy.action}
        {children}
        {code ? (
          <span className="mt-1 block font-mono text-xs text-muted-foreground">
            Kode: {code}
          </span>
        ) : null}
      </AlertBox>
      {onRetry || onReplace ? (
        <div className="flex flex-wrap gap-2">
          {canRetry && onRetry ? (
            <Button className="h-11 min-w-11" onClick={onRetry}>
              <RefreshCw aria-hidden />
              Proses ulang
            </Button>
          ) : null}
          {onReplace ? (
            <Button
              variant="outline"
              className="h-11 min-w-11"
              onClick={onReplace}
            >
              Ganti berkas
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Media metadata summary (review workspace)                                  */
/* -------------------------------------------------------------------------- */

export function MediaMetadataSummary({
  media,
  ocr,
  extractedLabel,
}: {
  media: KnowledgeExtractionMedia;
  ocr: ReturnType<typeof extractionOcr>;
  extractedLabel: string;
}) {
  const providerName = ocrProviderDisplayName(ocr);
  const label = ocrProviderLabel(ocr) ?? extractedLabel;
  return (
    <>
      <MetaItem label="Media">{label}</MetaItem>
      <MetaItem label="Halaman">
        {media.page_count} halaman · {media.embedded_text_pages} teks ·{" "}
        {media.ocr_pages} OCR · {media.ocr_empty_pages} kosong
      </MetaItem>
      {media.kind === "image" &&
      media.width !== null &&
      media.height !== null ? (
        <MetaItem label="Dimensi">
          {formatDimensions(media.width, media.height)} ·{" "}
          {formatMegapixels(media.width, media.height)}
        </MetaItem>
      ) : null}
      {ocr ? (
        <>
          <MetaItem label="Penyedia OCR">{providerName}</MetaItem>
          {ocr.provider === "neuralwatt" ? (
            <>
              <MetaItem label="Model">{OCR_MODEL_DISPLAY}</MetaItem>
              <MetaItem label="Tier">
                {ocrServiceTierLabel(ocr.service_tier)}
              </MetaItem>
            </>
          ) : null}
          <MetaItem label="OCR">
            {ocr.attempts} percobaan · {ocr.succeeded_pages} halaman
          </MetaItem>
          <MetaItem label="Token">
            input {formatOcrTokenCount(ocr.input_tokens)} · output{" "}
            {formatOcrTokenCount(ocr.output_tokens)}
            {ocr.provider === "neuralwatt"
              ? ` · cache ${formatOcrTokenCount(ocr.cached_input_tokens)}`
              : ""}
          </MetaItem>
          {ocr.provider === "neuralwatt" &&
          typeof ocr.energy_joules === "number" ? (
            <MetaItem label="Energi terukur">
              {formatOcrEnergy(ocr.energy_joules)}
              <span className="mt-0.5 block text-xs font-normal text-muted-foreground">
                Konsumsi energi terukur, bukan tagihan.
              </span>
            </MetaItem>
          ) : null}
          {ocr.provider === "neuralwatt" ? (
            <MetaItem label="Estimasi biaya (bukan tagihan)">
              {formatOcrEstimatedCostUsd(ocr.estimated_cost_usd)}
              <span className="mt-0.5 block text-xs font-normal text-muted-foreground">
                Estimasi dari tarif yang dikonfigurasi.
              </span>
            </MetaItem>
          ) : null}
        </>
      ) : null}
    </>
  );
}

/** Ref helper: revoke an object URL safely. */
export function revokeUrl(url: string | null | undefined) {
  if (url) URL.revokeObjectURL(url);
}
