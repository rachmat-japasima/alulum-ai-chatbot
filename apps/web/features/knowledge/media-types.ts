import { apiDownload } from "../../lib/api/client.ts";
import { endpoints } from "../../lib/api/endpoints.ts";
import {
  FALLBACK_KNOWLEDGE_INTAKE_POLICY,
  type KnowledgeExtractionMetadata,
  type KnowledgeExtractionMedia,
  type KnowledgeExtractionOCR,
  type KnowledgeExtractionOCRDeepSeek,
  type KnowledgeExtractionOCRNeuralwatt,
  type KnowledgeFormat,
  type KnowledgeIntakePolicy,
  type KnowledgeVersionSummary,
} from "../../lib/api/knowledge.ts";

/**
 * Local UI-only helpers on top of Forge's contract exports in
 * lib/api/knowledge.ts. The contract types/parser/fallback now come from
 * Forge; only the preview fetch helper remains local until Forge exports a
 * previewImage helper (endpoints.knowledge.preview is already exported).
 */

export type {
  KnowledgeExtractionMedia,
  KnowledgeExtractionOCR,
  KnowledgeExtractionOCRDeepSeek,
  KnowledgeExtractionOCRNeuralwatt,
};

/**
 * Product copy pending owner/Pixel confirmation (proposal §5.5 / §12.10 n2).
 * Kept in one place so the confirmed label and provider spelling can be
 * switched without touching components.
 */
export const OCR_PROVIDER_LABEL_DEEPSEEK = "OCR · DeepSeek Vision";
export const OCR_PROVIDER_LABEL_NEURALWATT =
  "OCR · Neuralwatt (DeepSeek V4.1 Flash)";
export const OCR_PROVIDER_LABEL_UNKNOWN = "OCR · Penyedia tidak dikenal";
export const OCR_PROVIDER_NEURALWATT_NAME = "Neuralwatt";
export const OCR_PROVIDER_DEEPSEEK_NAME = "DeepSeek";
export const OCR_MODEL_DISPLAY =
  "DeepSeek V4.1 Flash Flex (deepseek-v4.1-flash-flex)";

export function ocrServiceTierLabel(
  tier: "flex-10" | "flex-35",
): string {
  return tier === "flex-10" ? "Flex 10% (flex-10)" : "Flex 35% (flex-35)";
}

export type ResolvedKnowledgeIntakePolicy = KnowledgeIntakePolicy & {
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

export const FALLBACK_POLICY: ResolvedKnowledgeIntakePolicy = {
  ...FALLBACK_KNOWLEDGE_INTAKE_POLICY,
  supported_formats: ["txt", "md", "csv", "docx"],
  ocr_enabled: false,
  max_image_pixels: 40_000_000,
  max_image_side_px: 8_192,
  max_pdf_pages: 50,
  max_ocr_pages_per_version: 50,
  ocr_page_timeout_ms: 30_000,
  ocr_job_timeout_ms: 600_000,
  max_ocr_response_bytes: 8_388_608,
};

export const FALLBACK_POLICY_TEXT_ONLY = FALLBACK_POLICY;

function positiveInt(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isInteger(value) && value >= 1
    ? value
    : fallback;
}

/**
 * Narrows the additive policy fields Forge keeps optional in TS until all
 * callers migrate. Values come from the server or Forge's full fallback.
 */
export function normalizeIntakePolicy(
  policy: KnowledgeIntakePolicy | null | undefined,
): ResolvedKnowledgeIntakePolicy | null {
  if (!policy) return null;
  const formats = Array.isArray(policy.supported_formats)
    ? policy.supported_formats
    : FALLBACK_POLICY.supported_formats;
  const ocrEnabled = policy.ocr_enabled === true;
  const supported = ocrEnabled
    ? formats
    : formats.filter((format) => ["txt", "md", "csv", "docx"].includes(format));
  return {
    ...policy,
    supported_formats: supported,
    ocr_enabled: ocrEnabled,
    max_image_pixels: positiveInt(
      policy.max_image_pixels,
      FALLBACK_POLICY.max_image_pixels,
    ),
    max_image_side_px: positiveInt(
      policy.max_image_side_px,
      FALLBACK_POLICY.max_image_side_px,
    ),
    max_pdf_pages: positiveInt(
      policy.max_pdf_pages,
      FALLBACK_POLICY.max_pdf_pages,
    ),
    max_ocr_pages_per_version: positiveInt(
      policy.max_ocr_pages_per_version,
      FALLBACK_POLICY.max_ocr_pages_per_version,
    ),
    ocr_page_timeout_ms: positiveInt(
      policy.ocr_page_timeout_ms,
      FALLBACK_POLICY.ocr_page_timeout_ms,
    ),
    ocr_job_timeout_ms: positiveInt(
      policy.ocr_job_timeout_ms,
      FALLBACK_POLICY.ocr_job_timeout_ms,
    ),
    max_ocr_response_bytes: positiveInt(
      policy.max_ocr_response_bytes,
      FALLBACK_POLICY.max_ocr_response_bytes,
    ),
  };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

export function extractionMedia(
  meta: KnowledgeExtractionMetadata | null | undefined,
): KnowledgeExtractionMedia | null {
  if (!meta || !isRecord(meta.media)) return null;
  const media = meta.media;
  if (media.kind !== "image" && media.kind !== "pdf") return null;
  if (!["png", "jpg", "webp", "pdf"].includes(String(media.format))) return null;
  return media as KnowledgeExtractionMedia;
}

export function extractionOcr(
  meta: KnowledgeExtractionMetadata | null | undefined,
): KnowledgeExtractionOCR | null {
  if (!meta || !isRecord(meta.ocr)) return null;
  const ocr = meta.ocr;
  if (
    (ocr.provider !== "deepseek" && ocr.provider !== "neuralwatt") ||
    ocr.purpose !== "text_recognition"
  ) {
    return null;
  }
  return ocr as KnowledgeExtractionOCR;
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

export function ocrProviderLabel(
  ocr: KnowledgeExtractionOCR | null,
): string | null {
  if (!ocr) return null;
  if (ocr.provider === "deepseek") return OCR_PROVIDER_LABEL_DEEPSEEK;
  if (ocr.provider === "neuralwatt") return OCR_PROVIDER_LABEL_NEURALWATT;
  return OCR_PROVIDER_LABEL_UNKNOWN;
}

export function ocrProviderDisplayName(
  ocr: KnowledgeExtractionOCR | null,
): string | null {
  if (!ocr) return null;
  if (ocr.provider === "deepseek") return OCR_PROVIDER_DEEPSEEK_NAME;
  if (ocr.provider === "neuralwatt") return OCR_PROVIDER_NEURALWATT_NAME;
  return "Penyedia tidak dikenal";
}

export function versionExtractorLabel(version: VersionMediaInput): string {
  const ocr = extractionOcr(version.extraction_metadata);
  if (ocr) return ocrProviderLabel(ocr) ?? OCR_PROVIDER_LABEL_UNKNOWN;
  const rawOcr = version.extraction_metadata?.ocr;
  if (rawOcr && typeof rawOcr === "object" && !Array.isArray(rawOcr)) {
    return OCR_PROVIDER_LABEL_UNKNOWN;
  }
  if (versionIsPdf(version)) return "Teks PDF";
  if (versionIsImage(version)) return "OCR";
  return "Ekstraksi";
}

/** Uses Forge's endpoints.knowledge.preview path. */
export function previewPath(documentId: string, versionId: string): string {
  return endpoints.knowledge.preview(documentId, versionId);
}

/**
 * Forge does not export a previewImage/previewSource helper yet; this wraps
 * endpoints.knowledge.preview with the existing apiDownload client helper.
 */
export async function fetchPreview(
  documentId: string,
  versionId: string,
  signal?: AbortSignal,
) {
  return apiDownload(endpoints.knowledge.preview(documentId, versionId), {
    headers: { Accept: "image/png, image/jpeg, image/webp" },
    signal,
  });
}
