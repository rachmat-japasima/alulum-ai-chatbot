import { apiDownload } from "../../lib/api/client.ts";
import type {
  KnowledgeExtractionMetadata,
  KnowledgeFailureCode,
  KnowledgeIntakePolicy,
  KnowledgeVersionSummary,
} from "../../lib/api/knowledge.ts";

/**
 * Local contract fixtures for the Gate 3A/3 media/OCR additions.
 *
 * ponytail: Forge owns lib/api/knowledge.ts and lib/api/endpoints.ts and will
 * export these types/parsers/preview helper. Until that lands, the UI reads
 * the additive server fields through the helpers below. Remove the matching
 * local declarations once Forge's exports exist (see evidence report).
 */

export type KnowledgeFormat =
  | "txt"
  | "md"
  | "csv"
  | "docx"
  | "png"
  | "jpg"
  | "jpeg"
  | "webp"
  | "pdf";

export type MediaFormat = "png" | "jpg" | "jpeg" | "webp" | "pdf";

export const TEXT_FORMATS: readonly KnowledgeFormat[] = [
  "txt",
  "md",
  "csv",
  "docx",
];

export const MEDIA_FORMATS: readonly MediaFormat[] = [
  "png",
  "jpg",
  "jpeg",
  "webp",
  "pdf",
];

export type LocalKnowledgeFailureCode =
  | KnowledgeFailureCode
  | "PDF_ENCRYPTED"
  | "PDF_CORRUPT"
  | "PDF_PAGE_LIMIT"
  | "PDF_TOOL_FAILED"
  | "PDF_RENDER_FAILED"
  | "IMAGE_PIXEL_LIMIT"
  | "IMAGE_DECODE_ERROR"
  | "OCR_DISABLED"
  | "OCR_TIMEOUT"
  | "OCR_RATE_LIMITED"
  | "OCR_UPSTREAM_UNAVAILABLE"
  | "OCR_AUTH_FAILED"
  | "OCR_CONTENT_BLOCKED"
  | "OCR_REQUEST_REJECTED"
  | "OCR_RESPONSE_INVALID"
  | "OCR_RESPONSE_TOO_LARGE"
  | "OCR_TEXT_TRUNCATED"
  | "OCR_JOB_TIMEOUT";

export type LocalKnowledgeIntakePolicy = Omit<
  KnowledgeIntakePolicy,
  "supported_formats"
> & {
  supported_formats: KnowledgeFormat[];
  ocr_enabled: boolean;
  max_image_pixels: number;
  max_image_side_px: number;
  max_pdf_pages: number;
  max_ocr_pages_per_version: number;
  ocr_page_timeout_ms: number;
  ocr_job_timeout_ms: number;
  max_ocr_response_bytes: number;
};

export const FALLBACK_POLICY: LocalKnowledgeIntakePolicy = {
  supported_formats: ["txt", "md", "csv", "docx"],
  max_file_bytes: 25_000_000,
  max_multipart_request_bytes: 27_000_000,
  max_extraction_bytes: 5_242_880,
  max_extraction_runes: 1_200_000,
  max_extraction_json_bytes: 12_582_912,
  extraction_default_limit: 50_000,
  extraction_max_limit: 1_000_000,
  body_read_timeout_ms: 120_000,
  max_upload_attempts: 3,
  ocr_enabled: false,
  max_image_pixels: 40_000_000,
  max_image_side_px: 8192,
  max_pdf_pages: 50,
  max_ocr_pages_per_version: 50,
  ocr_page_timeout_ms: 30_000,
  ocr_job_timeout_ms: 600_000,
  max_ocr_response_bytes: 8_388_608,
};

const KNOWN_FORMATS = new Set<string>([
  "txt",
  "md",
  "csv",
  "docx",
  "png",
  "jpg",
  "jpeg",
  "webp",
  "pdf",
]);

function positiveInt(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isInteger(value) && value >= 1
    ? value
    : fallback;
}

/**
 * Reads the additive policy fields the current parser preserves at runtime.
 * Missing fields fall back to the safe text-only policy.
 */
export function normalizeIntakePolicy(
  policy: KnowledgeIntakePolicy | null | undefined,
): LocalKnowledgeIntakePolicy | null {
  if (!policy) return null;
  const raw = policy as Partial<LocalKnowledgeIntakePolicy>;
  const formats = Array.isArray(raw.supported_formats)
    ? raw.supported_formats.filter(
        (format): format is KnowledgeFormat =>
          typeof format === "string" && KNOWN_FORMATS.has(format),
      )
    : [];
  const ocrEnabled = raw.ocr_enabled === true;
  const supported = ocrEnabled
    ? formats
    : formats.filter((format) => TEXT_FORMATS.includes(format));
  return {
    ...FALLBACK_POLICY,
    ...policy,
    supported_formats: supported,
    ocr_enabled: ocrEnabled,
    max_image_pixels: positiveInt(
      raw.max_image_pixels,
      FALLBACK_POLICY.max_image_pixels,
    ),
    max_image_side_px: positiveInt(
      raw.max_image_side_px,
      FALLBACK_POLICY.max_image_side_px,
    ),
    max_pdf_pages: positiveInt(
      raw.max_pdf_pages,
      FALLBACK_POLICY.max_pdf_pages,
    ),
    max_ocr_pages_per_version: positiveInt(
      raw.max_ocr_pages_per_version,
      FALLBACK_POLICY.max_ocr_pages_per_version,
    ),
    ocr_page_timeout_ms: positiveInt(
      raw.ocr_page_timeout_ms,
      FALLBACK_POLICY.ocr_page_timeout_ms,
    ),
    ocr_job_timeout_ms: positiveInt(
      raw.ocr_job_timeout_ms,
      FALLBACK_POLICY.ocr_job_timeout_ms,
    ),
    max_ocr_response_bytes: positiveInt(
      raw.max_ocr_response_bytes,
      FALLBACK_POLICY.max_ocr_response_bytes,
    ),
  };
}

export type KnowledgeExtractor =
  | "txt-v1"
  | "md-v1"
  | "csv-v1"
  | "docx-v1"
  | "manual-v1"
  | "legacy"
  | "png-v1"
  | "jpg-v1"
  | "webp-v1"
  | "pdf-v1"
  | "unknown";

export type KnowledgeExtractionMedia = {
  kind: "image" | "pdf";
  format: "png" | "jpg" | "webp" | "pdf";
  page_count: number;
  width: number | null;
  height: number | null;
  embedded_text_pages: number;
  ocr_pages: number;
  ocr_empty_pages: number;
};

export type KnowledgeExtractionOCR = {
  provider: "deepseek";
  purpose: "text_recognition";
  attempts: number;
  succeeded_pages: number;
  input_tokens: number;
  output_tokens: number;
};

export type LocalKnowledgeExtractionMetadata = KnowledgeExtractionMetadata & {
  extractor: KnowledgeExtractor;
  media?: KnowledgeExtractionMedia | null;
  ocr?: KnowledgeExtractionOCR | null;
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

export function extractionMedia(
  meta:
    | KnowledgeExtractionMetadata
    | LocalKnowledgeExtractionMetadata
    | null
    | undefined,
): KnowledgeExtractionMedia | null {
  const media = (meta as LocalKnowledgeExtractionMetadata | null | undefined)
    ?.media;
  if (!isRecord(media)) return null;
  if (media.kind !== "image" && media.kind !== "pdf") return null;
  if (!["png", "jpg", "webp", "pdf"].includes(String(media.format))) return null;
  const numberOrNull = (value: unknown) =>
    typeof value === "number" ? value : null;
  return {
    kind: media.kind,
    format: media.format as KnowledgeExtractionMedia["format"],
    page_count: typeof media.page_count === "number" ? media.page_count : 1,
    width: numberOrNull(media.width),
    height: numberOrNull(media.height),
    embedded_text_pages:
      typeof media.embedded_text_pages === "number"
        ? media.embedded_text_pages
        : 0,
    ocr_pages: typeof media.ocr_pages === "number" ? media.ocr_pages : 0,
    ocr_empty_pages:
      typeof media.ocr_empty_pages === "number" ? media.ocr_empty_pages : 0,
  };
}

export function extractionOcr(
  meta:
    | KnowledgeExtractionMetadata
    | LocalKnowledgeExtractionMetadata
    | null
    | undefined,
): KnowledgeExtractionOCR | null {
  const ocr = (meta as LocalKnowledgeExtractionMetadata | null | undefined)
    ?.ocr;
  if (!isRecord(ocr)) return null;
  if (ocr.provider !== "deepseek" || ocr.purpose !== "text_recognition") {
    return null;
  }
  return {
    provider: "deepseek",
    purpose: "text_recognition",
    attempts: typeof ocr.attempts === "number" ? ocr.attempts : 0,
    succeeded_pages:
      typeof ocr.succeeded_pages === "number" ? ocr.succeeded_pages : 0,
    input_tokens: typeof ocr.input_tokens === "number" ? ocr.input_tokens : 0,
    output_tokens:
      typeof ocr.output_tokens === "number" ? ocr.output_tokens : 0,
  };
}

export function isImageMime(mimeType: string): boolean {
  return (
    mimeType === "image/png" ||
    mimeType === "image/jpeg" ||
    mimeType === "image/webp"
  );
}

export function isPdfMime(mimeType: string, filename = ""): boolean {
  return mimeType === "application/pdf" || /\.pdf$/iu.test(filename);
}

export type VersionMediaInput = Pick<
  KnowledgeVersionSummary,
  "mime_type" | "original_filename"
> & {
  extraction_metadata?: KnowledgeExtractionMetadata | null;
};

export function versionIsImage(version: VersionMediaInput): boolean {
  const media = extractionMedia(version.extraction_metadata);
  if (media) return media.kind === "image";
  return isImageMime(version.mime_type);
}

export function versionIsPdf(version: VersionMediaInput): boolean {
  const media = extractionMedia(version.extraction_metadata);
  if (media) return media.kind === "pdf";
  return isPdfMime(version.mime_type, version.original_filename);
}

export function versionIsMedia(version: VersionMediaInput): boolean {
  return versionIsImage(version) || versionIsPdf(version);
}

export function versionUsesOcr(version: VersionMediaInput): boolean {
  return extractionOcr(version.extraction_metadata) !== null;
}

export function versionExtractorLabel(version: VersionMediaInput): string {
  if (versionUsesOcr(version)) return "OCR · DeepSeek Vision";
  if (versionIsPdf(version)) return "Teks PDF";
  if (versionIsImage(version)) return "OCR";
  return "Ekstraksi";
}

/** Local stand-in for Forge's endpoints.knowledge.preview(id, versionId). */
export function previewPath(documentId: string, versionId: string): string {
  return `/knowledge/documents/${encodeURIComponent(documentId)}/versions/${encodeURIComponent(versionId)}/preview`;
}

/** Local stand-in for Forge's previewImage helper. */
export async function fetchPreview(
  documentId: string,
  versionId: string,
  signal?: AbortSignal,
) {
  return apiDownload(previewPath(documentId, versionId), {
    headers: { Accept: "image/png, image/jpeg, image/webp" },
    signal,
  });
}
