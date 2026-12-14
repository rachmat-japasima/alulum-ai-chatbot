import { ApiError } from "@/lib/api/client.ts";
import type {
  KnowledgeDocumentStatus,
  KnowledgeFailureCode,
  KnowledgeIntakePolicy,
  KnowledgeJobState,
  KnowledgeReviewDecision,
  KnowledgeVersionStatus,
} from "@/lib/api/knowledge.ts";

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

export const PDF_REJECTION_COPY =
  "PDF belum didukung di v1. Konversi ke DOCX atau unggah sebagai TXT/MD.";

/**
 * Client-side prevalidation is informational; Go remains authoritative for
 * canonical MIME, encoding, and observed type. 25 MB is the approved cap.
 */
export function validateUploadFile(
  file: File,
  policy: Pick<KnowledgeIntakePolicy, "supported_formats" | "max_file_bytes"> | null,
): string | null {
  if (isPdfFile(file)) return PDF_REJECTION_COPY;
  if (policy) {
    const extension = file.name.split(".").pop()?.toLowerCase() ?? "";
    if (
      !policy.supported_formats.includes(
        extension as KnowledgeIntakePolicy["supported_formats"][number],
      )
    ) {
      return "Unggah TXT, MD, CSV, atau DOCX.";
    }
    if (file.size > policy.max_file_bytes) {
      return `Ukuran berkas melebihi ${formatBytes(policy.max_file_bytes)}.`;
    }
  }
  return null;
}

export function fileSizeLabel(file: File): string {
  return formatBytes(file.size);
}

export function uploadTimeoutSeconds(policy: KnowledgeIntakePolicy | null): number {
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
      return "Unggah TXT, MD, CSV, atau DOCX.";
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
      return "Manajemen pengetahuan sementara tidak tersedia. Coba lagi.";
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
