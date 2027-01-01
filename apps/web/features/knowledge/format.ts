import { ApiError } from "../../lib/api/client.ts";
import type {
  KnowledgeDocumentStatus,
  KnowledgeExtractionWarning,
  KnowledgeFailureCode,
  KnowledgeFormat,
  KnowledgeIntakePolicy,
  KnowledgeJobState,
  KnowledgeReviewDecision,
  KnowledgeVersionStatus,
} from "../../lib/api/knowledge.ts";
import type { ResolvedKnowledgeIntakePolicy } from "./media-types.ts";

/** UI copy and formatting. Labels follow the approved Gate 2 Indonesian copy. */

export const STATUS_LABELS: Record<
  KnowledgeDocumentStatus | KnowledgeVersionStatus,
  string
> = {
  draft: "Draf",
  processing: "Diproses",
  pending_review: "Menunggu tinjauan",
  approved: "Disetujui",
  published: "Dipublikasikan",
  rejected: "Ditolak",
  failed: "Gagal",
  archived: "Diarsipkan",
  superseded: "Digantikan",
};

export function statusLabel(
  status: KnowledgeDocumentStatus | KnowledgeVersionStatus,
): string {
  return STATUS_LABELS[status] ?? status;
}

export function versionStatusLabel(
  status: KnowledgeVersionStatus,
  decision?: KnowledgeReviewDecision | null,
): string {
  if (status === "pending_review" && decision === "changes_requested") {
    return "Perlu koreksi";
  }
  return statusLabel(status);
}

export function reviewDecisionLabel(decision: KnowledgeReviewDecision): string {
  switch (decision) {
    case "approved":
      return "Disetujui";
    case "changes_requested":
      return "Minta koreksi";
    case "rejected":
      return "Ditolak";
  }
}

export function jobStateLabel(state: KnowledgeJobState): string {
  switch (state) {
    case "queued":
      return "Menunggu";
    case "leased":
      return "Berjalan";
    case "succeeded":
      return "Selesai";
    case "failed":
      return "Gagal";
    case "cancelled":
      return "Dibatalkan";
  }
}

const KNOWN_FAILURE_CODES: ReadonlySet<string> = new Set<KnowledgeFailureCode>([
  "UNSUPPORTED_TYPE",
  "EXTRACT_CORRUPT",
  "EXTRACT_EMPTY",
  "EXTRACT_TOO_LARGE",
  "SOURCE_UNAVAILABLE",
  "INTERNAL",
  "PDF_ENCRYPTED",
  "PDF_CORRUPT",
  "PDF_PAGE_LIMIT",
  "PDF_TOOL_FAILED",
  "PDF_RENDER_FAILED",
  "IMAGE_PIXEL_LIMIT",
  "IMAGE_DECODE_ERROR",
  "OCR_DISABLED",
  "OCR_TIMEOUT",
  "OCR_RATE_LIMITED",
  "OCR_UPSTREAM_UNAVAILABLE",
  "OCR_AUTH_FAILED",
  "OCR_CONTENT_BLOCKED",
  "OCR_REQUEST_REJECTED",
  "OCR_RESPONSE_INVALID",
  "OCR_RESPONSE_TOO_LARGE",
  "OCR_TEXT_TRUNCATED",
  "OCR_JOB_TIMEOUT",
  "OCR_TIER_MISMATCH",
  "OCR_COST_LIMIT",
]);

/** Returns failure copy only for the 26-code vocabulary; null otherwise. */
export function knownFailureCopy(
  code: string | null | undefined,
): { title: string; action: string } | null {
  if (!code || !KNOWN_FAILURE_CODES.has(code)) return null;
  return failureCopy(code as KnowledgeFailureCode);
}

/**
 * These failures require an operator to repair provider tier/config or the
 * configured cost cap before a retry can succeed, so user-facing reprocess
 * triggers stay hidden while the code is present.
 */
export function isNonReprocessableFailureCode(
  code: string | null | undefined,
): boolean {
  return code === "OCR_TIER_MISMATCH" || code === "OCR_COST_LIMIT";
}

export function failureCopy(code: KnowledgeFailureCode | null): {
  title: string;
  action: string;
} {
  switch (code) {
    case "UNSUPPORTED_TYPE":
      return {
        title: "Tipe berkas tidak didukung",
        action: "Unggah berkas pengganti yang didukung.",
      };
    case "EXTRACT_CORRUPT":
      return {
        title: "Berkas tidak dapat dibaca",
        action: "Unggah versi sumber yang sudah diperbaiki.",
      };
    case "EXTRACT_EMPTY":
      return {
        title: "Tidak ada teks yang dapat dibaca",
        action: "Unggah sumber dengan teks yang dapat dibaca.",
      };
    case "EXTRACT_TOO_LARGE":
      return {
        title: "Ekstraksi terlalu besar",
        action: "Unggah sumber yang lebih kecil.",
      };
    case "SOURCE_UNAVAILABLE":
      return {
        title: "Berkas sumber tidak tersedia",
        action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
      };
    case "INTERNAL":
      return {
        title: "Pemrosesan gagal",
        action: "Proses ulang sekali. Jika berulang, hubungi administrator sistem.",
      };
    case "PDF_ENCRYPTED":
      return {
        title: "PDF terkunci kata sandi",
        action: "Unggah PDF tanpa kata sandi atau proteksi.",
      };
    case "PDF_CORRUPT":
      return {
        title: "PDF rusak atau tidak valid",
        action: "Unggah ulang PDF yang dapat dibuka di pembaca PDF.",
      };
    case "PDF_PAGE_LIMIT":
      return {
        title: "PDF melebihi batas halaman",
        action: "Unggah PDF maksimal 50 halaman.",
      };
    case "PDF_TOOL_FAILED":
      return {
        title: "Alat PDF gagal memproses berkas",
        action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
      };
    case "PDF_RENDER_FAILED":
      return {
        title: "Halaman PDF tidak dapat dirender",
        action: "Proses ulang atau unggah PDF dengan kualitas lebih baik.",
      };
    case "IMAGE_PIXEL_LIMIT":
      return {
        title: "Resolusi gambar terlalu besar",
        action:
          "Perkecil gambar agar maksimal 40 megapiksel dan sisi terpanjang 8192 piksel.",
      };
    case "IMAGE_DECODE_ERROR":
      return {
        title: "Gambar tidak dapat dibaca",
        action: "Unggah gambar PNG, JPG, atau WebP yang valid.",
      };
    case "OCR_DISABLED":
      return {
        title: "Layanan OCR sedang tidak aktif",
        action: "Hubungi administrator sistem atau unggah berkas teks.",
      };
    case "OCR_TIMEOUT":
      return {
        title: "Waktu proses OCR habis",
        action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
      };
    case "OCR_RATE_LIMITED":
      return {
        title: "Layanan OCR sedang sibuk",
        action: "Coba proses ulang beberapa saat lagi.",
      };
    case "OCR_UPSTREAM_UNAVAILABLE":
      return {
        title: "Layanan OCR sementara tidak tersedia",
        action: "Coba proses ulang beberapa saat lagi.",
      };
    case "OCR_AUTH_FAILED":
      return {
        title: "Konfigurasi layanan OCR bermasalah",
        action: "Hubungi administrator sistem; jangan unggah ulang berulang kali.",
      };
    case "OCR_CONTENT_BLOCKED":
      return {
        title: "Konten halaman ditolak layanan OCR",
        action: "Periksa halaman atau unggah sumber teks pengganti.",
      };
    case "OCR_REQUEST_REJECTED":
      return {
        title: "Halaman ditolak layanan OCR",
        action: "Unggah ulang berkas atau gunakan sumber teks.",
      };
    case "OCR_RESPONSE_INVALID":
      return {
        title: "Respons layanan OCR tidak valid",
        action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
      };
    case "OCR_RESPONSE_TOO_LARGE":
      return {
        title: "Respons layanan OCR terlalu besar",
        action: "Pecah berkas menjadi bagian lebih kecil atau unggah sumber teks.",
      };
    case "OCR_TEXT_TRUNCATED":
      return {
        title: "Teks OCR terpotong",
        action: "Pecah berkas menjadi bagian lebih kecil lalu unggah ulang.",
      };
    case "OCR_JOB_TIMEOUT":
      return {
        title: "Waktu proses OCR total habis",
        action: "Pecah berkas atau unggah sumber yang lebih ringan.",
      };
    case "OCR_TIER_MISMATCH":
      return {
        title: "Tier layanan OCR tidak sesuai",
        action:
          "Permintaan dihentikan untuk mencegah biaya di luar kesepakatan. Hubungi administrator sistem sebelum memproses ulang.",
      };
    case "OCR_COST_LIMIT":
      return {
        title: "Batas biaya OCR tercapai",
        action:
          "Batas biaya OCR tercapai atau belum dapat diverifikasi. Hubungi administrator sistem; berkas tidak dikirim ke penyedia.",
      };
    default:
      return {
        title: "Pemrosesan gagal",
        action: "Proses ulang atau unggah berkas pengganti.",
      };
  }
}

const dateFormatter = new Intl.DateTimeFormat("id-ID", {
  dateStyle: "medium",
  timeZone: "Asia/Jakarta",
});

const dateTimeFormatter = new Intl.DateTimeFormat("id-ID", {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "Asia/Jakarta",
});

export function formatDate(iso: string | null | undefined): string {
  if (!iso) return "—";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "—" : dateFormatter.format(date);
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "—" : dateTimeFormatter.format(date);
}

export function formatValidity(
  validFrom: string | null,
  validUntil: string | null,
): string {
  if (!validFrom && !validUntil) return "Tanpa batas masa berlaku";
  if (validFrom && validUntil) {
    return `${formatDate(validFrom)} – ${formatDate(validUntil)}`;
  }
  return validFrom
    ? `Mulai ${formatDate(validFrom)}`
    : `Sampai ${formatDate(validUntil)}`;
}

export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined) return "—";
  if (bytes < 1024) return `${bytes} byte`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toLocaleString("id-ID", {
    maximumFractionDigits: 1,
  })} MB`;
}

export function shortHash(hash: string | null | undefined): string {
  return hash ? `${hash.slice(0, 8)}…` : "—";
}

/** Unicode code-point count, matching the server's 2000-rune notes cap. */
export function codePointLength(value: string): number {
  return Array.from(value).length;
}

export function fileTypeLabel(mimeType: string, filename: string): string {
  const extension = filename.split(".").pop()?.toUpperCase();
  if (extension) return extension;
  if (mimeType.includes("pdf")) return "PDF";
  return mimeType || "Berkas";
}

export function versionFileMeta(
  filename: string,
  mimeType: string,
  size: number | null,
  versionNumber: number,
): string {
  return `${fileTypeLabel(mimeType, filename)} · ${formatBytes(size)} · v${versionNumber}`;
}

export function documentSearchSummary(input: {
  q?: string;
  category?: string;
  statusLabel?: string;
}): string {
  const parts: string[] = [];
  if (input.q) parts.push(`“${input.q}”`);
  if (input.statusLabel) parts.push(`status ${input.statusLabel}`);
  if (input.category) parts.push(`kategori ${input.category}`);
  return parts.length > 0 ? parts.join(" · ") : "semua dokumen";
}

export function ageLabel(seconds: number): string {
  if (seconds < 60) return `${Math.max(0, Math.round(seconds))}d`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m ${String(seconds % 60).padStart(2, "0")}d`;
  }
  const hours = Math.floor(minutes / 60);
  return `${hours}j ${String(minutes % 60).padStart(2, "0")}m`;
}

const PDF_EXTENSION = /\.pdf$/iu;

export function isPdfFile(file: File): boolean {
  return PDF_EXTENSION.test(file.name) || file.type === "application/pdf";
}

export const FORMAT_LABELS: Record<KnowledgeFormat, string> = {
  txt: "TXT",
  md: "MD",
  csv: "CSV",
  docx: "DOCX",
  png: "PNG",
  jpg: "JPG",
  jpeg: "JPEG",
  webp: "WEBP",
  pdf: "PDF",
};

/**
 * Uppercase labels in policy order. jpg/jpeg are one visual format: JPEG is
 * dropped when JPG is already listed so the approved strip shows 8 chips.
 */
export function supportedLabels(formats: readonly KnowledgeFormat[]): string[] {
  const labels: string[] = [];
  const hasJpg = formats.includes("jpg");
  for (const format of formats) {
    if (format === "jpeg" && hasJpg) continue;
    const label = FORMAT_LABELS[format];
    if (label && !labels.includes(label)) labels.push(label);
  }
  return labels;
}

export function formatStrip(formats: readonly KnowledgeFormat[]): string {
  return supportedLabels(formats).join(" · ");
}

export function supportedFormatsDescription(
  formats: readonly KnowledgeFormat[],
): string {
  return `Format yang tersedia: ${supportedLabels(formats).join(", ")}.`;
}

const FORMAT_EXTENSIONS: Record<KnowledgeFormat, string> = {
  txt: ".txt",
  md: ".md",
  csv: ".csv",
  docx: ".docx",
  png: ".png",
  jpg: ".jpg",
  jpeg: ".jpeg",
  webp: ".webp",
  pdf: ".pdf",
};

export function acceptForFormats(formats: readonly KnowledgeFormat[]): string {
  const extensions: string[] = [];
  const add = (extension: string) => {
    if (!extensions.includes(extension)) extensions.push(extension);
  };
  for (const format of formats) {
    add(FORMAT_EXTENSIONS[format]);
    // Either alias accepts both .jpg and .jpeg.
    if (format === "jpg") add(".jpeg");
    if (format === "jpeg") add(".jpg");
  }
  return extensions.join(",");
}

export function uploadLimitLabel(bytes: number): string {
  if (bytes >= 1_000_000) {
    return `${(bytes / 1_000_000).toLocaleString("id-ID", {
      maximumFractionDigits: 1,
    })} MB`;
  }
  return formatBytes(bytes);
}

export function uploadFormatHelper(
  policy: Pick<
    ResolvedKnowledgeIntakePolicy,
    "supported_formats" | "max_file_bytes"
  >,
): string {
  return `${supportedLabels(policy.supported_formats).join(", ")} · maks ${uploadLimitLabel(policy.max_file_bytes)}`;
}

export function fileFormatFromName(name: string): string {
  const extension = name.includes(".") ? name.split(".").pop() ?? "" : "";
  return extension.toLowerCase();
}

export function isMediaFileFormat(format: string): boolean {
  return ["png", "jpg", "jpeg", "webp", "pdf"].includes(format);
}

export function isImageFileFormat(format: string): boolean {
  return ["png", "jpg", "jpeg", "webp"].includes(format);
}

/**
 * Client-side prevalidation is informational; Go remains authoritative for
 * canonical MIME, encoding, and observed type.
 */
export function validateUploadFile(
  file: File,
  policy:
    | Pick<
        ResolvedKnowledgeIntakePolicy,
        "supported_formats" | "max_file_bytes"
      >
    | null,
): string | null {
  if (!policy) return null;
  const extension = fileFormatFromName(file.name);
  const formats = policy.supported_formats;
  const imageAlias =
    (extension === "jpg" || extension === "jpeg") &&
    (formats.includes("jpg") || formats.includes("jpeg"));
  const accepted =
    imageAlias || (formats as readonly string[]).includes(extension);
  if (!accepted) {
    return `Format berkas tidak didukung. Gunakan: ${supportedLabels(formats).join(", ")}.`;
  }
  if (file.size > policy.max_file_bytes) {
    return `Ukuran berkas melebihi ${formatBytes(policy.max_file_bytes)}.`;
  }
  return null;
}

export const IMAGE_DECODE_ERROR_COPY =
  "Gambar tidak dapat dibaca. Unggah gambar PNG, JPG, atau WebP yang valid.";

export function imageDimensionError(
  width: number,
  height: number,
  limits: { max_image_pixels: number; max_image_side_px: number },
): string | null {
  if (
    width * height > limits.max_image_pixels ||
    width > limits.max_image_side_px ||
    height > limits.max_image_side_px
  ) {
    return `Dimensi gambar melebihi batas (${limits.max_image_pixels} piksel total, sisi maksimal ${limits.max_image_side_px} px). Perkecil gambar lalu unggah ulang.`;
  }
  return null;
}

const PAGE_NUMBER_PATTERN = /(?:halaman|page)\s*[:#]?\s*(\d+)/iu;

function isPositiveSeconds(value: number | undefined): value is number {
  return (
    typeof value === "number" &&
    Number.isFinite(value) &&
    Number.isInteger(value) &&
    value >= 1
  );
}

export function warningCopy(
  warning: KnowledgeExtractionWarning,
  ocrPageTimeoutSeconds?: number,
): string {
  if (
    warning.message.startsWith("Halaman ") ||
    warning.message.startsWith("Teks berasal dari OCR")
  ) {
    return warning.message;
  }
  const page = PAGE_NUMBER_PATTERN.exec(warning.message)?.[1];
  if (warning.code === "OCR_EMPTY_PAGE" && page) {
    return `Halaman ${page}: tidak ada teks terdeteksi. Periksa gambar sumber.`;
  }
  if (
    (warning.code === "OCR_TIMEOUT" || warning.code === "OCR_PAGE_TIMEOUT") &&
    page
  ) {
    return isPositiveSeconds(ocrPageTimeoutSeconds)
      ? `Halaman ${page}: OCR melewati batas waktu ${ocrPageTimeoutSeconds} detik.`
      : `Halaman ${page}: OCR melewati batas waktu layanan.`;
  }
  return warning.message;
}

const tokenFormatter = new Intl.NumberFormat("id-ID", {
  maximumFractionDigits: 0,
});
const energyFormatter = new Intl.NumberFormat("id-ID", {
  maximumFractionDigits: 2,
});
const costFormatter = new Intl.NumberFormat("id-ID", {
  style: "currency",
  currency: "USD",
  minimumFractionDigits: 2,
  maximumFractionDigits: 4,
});

export function formatOcrTokenCount(value: number): string {
  return `${tokenFormatter.format(value)} token`;
}

export function formatOcrEnergy(joules: number): string {
  return `${energyFormatter.format(joules)} J`;
}

export function formatOcrEstimatedCostUsd(value: number): string {
  return costFormatter.format(value);
}

export function fileSizeLabel(file: File): string {
  return formatBytes(file.size);
}

export function formatDimensions(width: number, height: number): string {
  return `${width.toLocaleString("id-ID")} x ${height.toLocaleString("id-ID")} px`;
}

export function formatMegapixels(width: number, height: number): string {
  return `${((width * height) / 1_000_000).toLocaleString("id-ID", {
    maximumFractionDigits: 1,
  })} MP`;
}

export function versionMediaFileMeta(
  version: {
    original_filename: string;
    mime_type: string;
    size_bytes: number | null;
    version_number: number;
    extraction_metadata?: { media?: unknown } | null;
  },
  media: {
    kind: "image" | "pdf";
    page_count: number;
    width: number | null;
    height: number | null;
  } | null,
): string {
  const base = `${fileTypeLabel(version.mime_type, version.original_filename)} · ${formatBytes(version.size_bytes)}`;
  const detail = media
    ? media.kind === "image" && media.width !== null && media.height !== null
      ? ` · ${formatDimensions(media.width, media.height)}`
      : media.kind === "pdf"
        ? ` · ${media.page_count} halaman`
        : ""
    : "";
  return `${base}${detail} · v${version.version_number}`;
}

export function uploadTimeoutSeconds(
  policy: Pick<KnowledgeIntakePolicy, "body_read_timeout_ms"> | null,
): number {
  return Math.round((policy?.body_read_timeout_ms ?? 120_000) / 1000);
}

/** User-facing, internals-safe copy for K6 error codes. */
export function knowledgeErrorCopy(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return "Pengetahuan tidak dapat dimuat. Periksa koneksi lalu coba lagi.";
  }
  switch (error.code) {
    case "UNAUTHENTICATED":
      return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
    case "FORBIDDEN":
      return "Anda tidak memiliki izin untuk tindakan ini.";
    case "SCOPE_FORBIDDEN":
      return "Item ini berada di luar cakupan unit Anda.";
    case "MFA_REQUIRED":
      return "Selesaikan MFA sebelum melanjutkan.";
    case "ONBOARDING_REQUIRED":
      return "Selesaikan onboarding sebelum melanjutkan.";
    case "KNOWLEDGE_DOCUMENT_NOT_FOUND":
      return "Dokumen tidak tersedia.";
    case "KNOWLEDGE_VERSION_NOT_FOUND":
      return "Versi ini bukan bagian dari dokumen tersebut.";
    case "SOURCE_OBJECT_NOT_FOUND":
      return "Berkas sumber tidak ditemukan. Hubungi administrator.";
    case "REVISION_CONFLICT":
      return "Data telah berubah. Muat ulang versi terbaru lalu coba lagi.";
    case "INVALID_STATE_TRANSITION":
      return "Muat ulang. Tindakan ini sudah tidak tersedia.";
    case "IDEMPOTENCY_KEY_REUSED":
      return "Gunakan kunci baru untuk unggahan yang berbeda.";
    case "IDEMPOTENCY_IN_PROGRESS":
      return "Unggahan sebelumnya masih diselesaikan. Tunggu sebentar.";
    case "UPLOAD_ATTEMPTS_EXHAUSTED":
      return "Unggahan ini sudah memakai tiga percobaan. Hubungi administrator.";
    case "REQUEST_TIMEOUT":
      return "Unggahan memakan waktu terlalu lama. Coba lagi di koneksi lebih cepat.";
    case "REQUEST_TOO_LARGE":
      return "Formulir unggahan terlalu besar.";
    case "FILE_TOO_LARGE":
      return "Berkas sumber terlalu besar.";
    case "UNSUPPORTED_FILE_TYPE":
      return "Format berkas tidak didukung. Gunakan salah satu format yang tertera pada halaman unggah.";
    case "IMAGE_PIXEL_LIMIT": {
      const maxPixels = error.details?.max_pixels;
      const maxSide = error.details?.max_side_px;
      if (
        typeof maxPixels === "number" &&
        Number.isFinite(maxPixels) &&
        maxPixels > 0 &&
        typeof maxSide === "number" &&
        Number.isFinite(maxSide) &&
        maxSide > 0
      ) {
        return `Dimensi gambar melebihi batas (${maxPixels} piksel total, sisi maksimal ${maxSide} px). Perkecil gambar lalu unggah ulang.`;
      }
      return "Dimensi gambar terlalu besar. Perkecil gambar lalu unggah ulang.";
    }
    case "PREVIEW_NOT_SUPPORTED":
      return "Pratinjau gambar tidak tersedia untuk format ini. Unduh berkas sumber untuk membukanya.";
    case "IMAGE_DECODE_ERROR":
      return IMAGE_DECODE_ERROR_COPY;
    case "INVALID_FILE_ENCODING":
      return "Simpan berkas sebagai UTF-8 valid tanpa karakter NUL.";
    case "EXTRACTION_TOO_LARGE":
      return "Ekstraksi terlalu besar.";
    case "EXTRACTION_EMPTY":
      return "Tambahkan teks ekstraksi sebelum menyetujui atau memublikasikan.";
    case "EXTRACTION_CHUNK_LIMIT":
      return "Perpendek ekstraksi agar berada dalam batas chunk publikasi.";
    case "INVALID_VALIDITY_WINDOW":
      return "Tanggal berlaku sampai harus pada atau setelah tanggal mulai.";
    case "INVALID_DECISION":
      return "Pilih setujui, minta koreksi, atau tolak.";
    case "INVALID_REASON":
      return "Masukkan alasan antara 3 dan 500 karakter.";
    case "INVALID_EXTRACTION_WINDOW":
      return "Pilih rentang ekstraksi yang valid.";
    case "INVALID_PAGINATION":
      return "Pilih halaman yang valid.";
    case "STORAGE_UNAVAILABLE":
      return "Penyimpanan sumber sementara tidak tersedia. Coba lagi.";
    case "STORAGE_INTEGRITY_ERROR":
      return "Berkas sumber memerlukan perhatian administrator.";
    case "KNOWLEDGE_UNAVAILABLE":
      return "Layanan pengetahuan sementara tidak tersedia. Coba lagi.";
    case "INVALID_RESPONSE":
      return "Respons pengetahuan tidak valid. Muat ulang halaman.";
    default:
      if (error.status === 401) {
        return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
      }
      if (error.status === 403) {
        return "Anda tidak memiliki izin untuk tindakan ini.";
      }
      if (error.status === 404) return "Data tidak ditemukan.";
      if (error.status === 409) {
        return "Data telah berubah. Muat ulang lalu coba lagi.";
      }
      if (error.status === 413) return "Berkas atau formulir terlalu besar.";
      if (error.status === 422) {
        return "Periksa kembali isian dan berkas yang dipilih.";
      }
      if (error.status === 503) {
        return "Layanan pengetahuan sementara tidak tersedia. Coba lagi.";
      }
      return "Tindakan tidak dapat diselesaikan. Coba lagi.";
  }
}
