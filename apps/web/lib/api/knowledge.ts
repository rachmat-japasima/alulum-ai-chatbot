import { ApiError, apiDownload, apiRequest, apiUrl } from "./client.ts";
import { endpoints } from "./endpoints.ts";
import type { Permission } from "../auth/types.ts";

/**
 * Typed browser client for the 16 accepted K6/K7 knowledge operations. Called
 * only from the browser; the K7 BFF forwards to Go. Page parsers require the
 * exact `{ data, meta.pagination }` envelope instead of trusting shapes.
 */

export const KNOWLEDGE_UPLOAD_TIMEOUT_MS = 120_000;
export const KNOWLEDGE_VERSION_NOTES_MAX = 2000;
const KNOWLEDGE_REVIEW_HISTORY_MAX = 100;
const KNOWLEDGE_READ_TIMEOUT_MS = 15_000;

export type KnowledgeDocumentStatus =
  | "draft"
  | "processing"
  | "pending_review"
  | "approved"
  | "published"
  | "rejected"
  | "failed"
  | "archived";

export type KnowledgeVersionStatus =
  | "processing"
  | "pending_review"
  | "approved"
  | "published"
  | "rejected"
  | "superseded"
  | "archived"
  | "failed";

export type KnowledgeReviewDecision =
  | "approved"
  | "changes_requested"
  | "rejected";

export type KnownFailureCode =
  | "UNSUPPORTED_TYPE"
  | "EXTRACT_CORRUPT"
  | "EXTRACT_EMPTY"
  | "EXTRACT_TOO_LARGE"
  | "SOURCE_UNAVAILABLE"
  | "INTERNAL"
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
  | "OCR_JOB_TIMEOUT"
  | "OCR_TIER_MISMATCH"
  | "OCR_COST_LIMIT";

/** `UNKNOWN` is consumer-local and never sent on the wire. */
export type KnowledgeFailureCode = KnownFailureCode | "UNKNOWN";

export type KnowledgeJobState =
  | "queued"
  | "leased"
  | "succeeded"
  | "failed"
  | "cancelled";

export type KnowledgeJobKind = "extract" | "ocr";

export type KnowledgeIngestionJobSummary = {
  id: string;
  kind: KnowledgeJobKind;
  state: KnowledgeJobState;
  attempts: number;
  max_attempts: number;
  available_at: string;
  lease_expires_at: string | null;
  last_error_code: string | null;
  updated_at: string;
  age_seconds: number;
  attention: boolean;
};

export type KnowledgeVersionSummary = {
  id: string;
  document_id: string;
  version_number: number;
  status: KnowledgeVersionStatus;
  original_filename: string;
  mime_type: string;
  size_bytes: number | null;
  extraction_char_count: number | null;
  extraction_byte_count: number | null;
  language: string;
  revision: number;
  created_by: string;
  created_at: string;
  updated_at: string;
  created_by_display_name: string;
  academic_year: string | null;
  valid_from: string | null;
  valid_until: string | null;
  failure_code: KnowledgeFailureCode | null;
  extracted_at: string | null;
  approved_at: string | null;
  published_at: string | null;
  superseded_at: string | null;
  archived_at: string | null;
  reviewed_by: string | null;
  reviewed_by_display_name: string | null;
  published_by: string | null;
  published_by_display_name: string | null;
  latest_job: KnowledgeIngestionJobSummary | null;
  content_sha256: string | null;
  version_notes: string | null;
};

export type KnowledgeDocumentSummary = {
  id: string;
  title: string;
  category: string;
  education_unit_id: string;
  status: KnowledgeDocumentStatus;
  revision: number;
  created_by: string;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
  latest_version: KnowledgeVersionSummary;
  published_version: KnowledgeVersionSummary | null;
  latest_version_status: KnowledgeVersionStatus;
  has_published_version: boolean;
  version_count: number;
  archive_reason: string | null;
  latest_review_decision: KnowledgeReviewDecision | null;
};

export type KnowledgeExtractionWarning = {
  code: string;
  message: string;
};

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

export type KnowledgeExtractionOCRDeepSeek = {
  provider: "deepseek";
  purpose: "text_recognition";
  attempts: number;
  succeeded_pages: number;
  input_tokens: number;
  output_tokens: number;
};

export type KnowledgeExtractionOCRNeuralwatt = {
  provider: "neuralwatt";
  purpose: "text_recognition";
  attempts: number;
  succeeded_pages: number;
  input_tokens: number;
  output_tokens: number;
  model: "deepseek-v4.1-flash-flex";
  service_tier: "flex-10" | "flex-35";
  cached_input_tokens: number;
  energy_joules?: number;
  estimated_cost_usd: number;
};

export type KnowledgeExtractionOCR =
  | KnowledgeExtractionOCRDeepSeek
  | KnowledgeExtractionOCRNeuralwatt;

export type KnowledgeExtractionMetadata = {
  extractor: KnowledgeExtractor;
  extractor_version: string;
  content_sha256: string;
  extraction_char_count: number;
  extraction_byte_count: number;
  warnings: KnowledgeExtractionWarning[];
  manual_edited_by: string | null;
  manual_edited_at: string | null;
  latest_extraction_transition_reason: string | null;
  discarded_manual_edit: boolean;
  media?: KnowledgeExtractionMedia | null;
  ocr?: KnowledgeExtractionOCR | null;
};

export type KnowledgeReviewSummary = {
  decision: KnowledgeReviewDecision;
  notes: string;
  reviewer_id: string;
  reviewer_display_name: string;
  created_at: string;
};

export type KnowledgeDocumentDetail = KnowledgeDocumentSummary & {
  latest_review: KnowledgeReviewSummary | null;
  latest_extraction_metadata: KnowledgeExtractionMetadata;
  archive: { archived_by: string | null } | null;
};

export type KnowledgeVersionDetail = KnowledgeVersionSummary & {
  extraction_metadata: KnowledgeExtractionMetadata;
  last_review: KnowledgeReviewSummary | null;
  reviews: KnowledgeReviewSummary[];
  review_count: number;
  previous_extraction_sha256: string | null;
};

export type KnowledgeExtractionPreview = {
  version_id: string;
  revision: number;
  content_sha256: string;
  offset: number;
  limit: number;
  total_chars: number;
  text: string;
  has_more: boolean;
  next_offset: number | null;
};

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

export type KnowledgeIntakePolicy = {
  supported_formats: KnowledgeFormat[];
  max_file_bytes: number;
  max_multipart_request_bytes: number;
  max_extraction_bytes: number;
  max_extraction_runes: number;
  max_extraction_json_bytes: number;
  extraction_default_limit: number;
  extraction_max_limit: number;
  body_read_timeout_ms: number;
  max_upload_attempts: number;
  // Required on the wire and enforced by parseIntakePolicy; optional in this
  // type only so the legacy Slice-owned fallback literal in upload-flow keeps
  // compiling until that fallback is updated in the UI slice.
  ocr_enabled?: boolean;
  max_image_pixels?: number;
  max_image_side_px?: number;
  max_pdf_pages?: number;
  max_ocr_pages_per_version?: number;
  ocr_page_timeout_ms?: number;
  ocr_job_timeout_ms?: number;
  max_ocr_response_bytes?: number;
};

export const FALLBACK_KNOWLEDGE_INTAKE_POLICY: KnowledgeIntakePolicy = {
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
  max_image_side_px: 8_192,
  max_pdf_pages: 50,
  max_ocr_pages_per_version: 50,
  ocr_page_timeout_ms: 30_000,
  ocr_job_timeout_ms: 600_000,
  max_ocr_response_bytes: 8_388_608,
};

export type KnowledgeIntakeLookup = {
  found: boolean;
  state: "in_progress" | "completed" | null;
  attempts: number;
  result: CreateKnowledgeIntakeResult | null;
};

export type CreateKnowledgeIntakeResult = {
  document: KnowledgeDocumentSummary;
  version: KnowledgeVersionSummary;
};

export type KnowledgeExtractionUpdateResult = {
  version: KnowledgeVersionSummary;
  previous_sha256: string | null;
  content_sha256: string;
  reason: string;
};

export type KnowledgeReviewResult = {
  version: KnowledgeVersionSummary;
  review: KnowledgeReviewSummary;
};

export type KnowledgeVersionResult = {
  version: KnowledgeVersionSummary;
  published_version: KnowledgeVersionSummary | null;
};

export type KnowledgeReprocessResult = {
  version: KnowledgeVersionSummary;
  discarded_manual_edit: boolean;
  job: KnowledgeIngestionJobSummary;
};

export type KnowledgeArchiveResult = {
  document: KnowledgeDocumentSummary;
  archived_version_ids: string[];
  cancelled_job_ids: string[];
  archive_reason: string;
};

export type Pagination = {
  limit: number;
  offset: number;
  total: number;
};

export type KnowledgeDocumentPage = {
  documents: KnowledgeDocumentSummary[];
  pagination: Pagination;
};

export type KnowledgeVersionPage = {
  versions: KnowledgeVersionSummary[];
  pagination: Pagination;
};

export type KnowledgeUploadInput = {
  file: File;
  title?: string;
  educationUnitId?: string;
  category?: string;
  language?: string;
  academicYear?: string;
  validFrom?: string;
  validUntil?: string;
  versionNotes?: string;
};

export type KnowledgeVersionUploadInput = {
  file: File;
  language?: string;
  academicYear?: string;
  validFrom?: string;
  validUntil?: string;
  versionNotes?: string;
};

export type UploadProgress = {
  loaded: number;
  total: number | null;
  lengthComputable: boolean;
  percent: number | null;
};

export type UploadAttemptOptions = {
  idempotencyKey: string;
  attempt: number;
  signal?: AbortSignal;
  /** XHR timeout. Defaults to the approved 120-second upload deadline. */
  timeoutMs?: number;
  onProgress?: (progress: UploadProgress) => void;
  /** Test seam; production uses the platform XMLHttpRequest. */
  createXhr?: () => XMLHttpRequest;
};

const DOCUMENT_STATUSES: readonly KnowledgeDocumentStatus[] = [
  "draft",
  "processing",
  "pending_review",
  "approved",
  "published",
  "rejected",
  "failed",
  "archived",
];

const VERSION_STATUSES: readonly KnowledgeVersionStatus[] = [
  "processing",
  "pending_review",
  "approved",
  "published",
  "rejected",
  "superseded",
  "archived",
  "failed",
];

const REVIEW_DECISIONS: readonly KnowledgeReviewDecision[] = [
  "approved",
  "changes_requested",
  "rejected",
];

const KNOWN_FAILURE_CODES: ReadonlySet<string> = new Set<KnownFailureCode>([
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
const FAILURE_CODE_PATTERN = /^[A-Z][A-Z0-9_]{0,79}$/u;
const MEDIA_FORMATS: readonly KnowledgeFormat[] = ["png", "jpg", "jpeg", "webp", "pdf"];
const KNOWLEDGE_FORMATS: readonly KnowledgeFormat[] = [
  "txt",
  "md",
  "csv",
  "docx",
  ...MEDIA_FORMATS,
];
const KNOWN_EXTRACTORS: ReadonlySet<string> = new Set<KnowledgeExtractor>([
  "txt-v1",
  "md-v1",
  "csv-v1",
  "docx-v1",
  "manual-v1",
  "legacy",
  "png-v1",
  "jpg-v1",
  "webp-v1",
  "pdf-v1",
]);
const MEDIA_KINDS: readonly KnowledgeExtractionMedia["kind"][] = ["image", "pdf"];
const MEDIA_FORMAT_VALUES: readonly KnowledgeExtractionMedia["format"][] = [
  "png",
  "jpg",
  "webp",
  "pdf",
];

const JOB_STATES: readonly KnowledgeJobState[] = [
  "queued",
  "leased",
  "succeeded",
  "failed",
  "cancelled",
];

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function invalidResponse(): ApiError {
  return new ApiError(
    "Respons pengetahuan tidak valid.",
    502,
    "INVALID_RESPONSE",
  );
}

function hasString(value: Record<string, unknown>, key: string): boolean {
  return typeof value[key] === "string";
}

function nullableString(value: Record<string, unknown>, key: string): boolean {
  return value[key] === null || typeof value[key] === "string";
}

function nullableNumber(value: Record<string, unknown>, key: string): boolean {
  return value[key] === null || typeof value[key] === "number";
}

const SHA256_PATTERN = /^[0-9a-f]{64}$/u;

function isSha256(value: unknown): value is string {
  return typeof value === "string" && SHA256_PATTERN.test(value);
}

function nullableSha256(value: Record<string, unknown>, key: string): boolean {
  return value[key] === null || isSha256(value[key]);
}

function isVersionNotes(value: unknown): value is string {
  return (
    typeof value === "string" &&
    Array.from(value).length <= KNOWLEDGE_VERSION_NOTES_MAX
  );
}

function nullableVersionNotes(
  value: Record<string, unknown>,
  key: string,
): boolean {
  return value[key] === null || isVersionNotes(value[key]);
}

function isNonNegativeInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 0;
}

function isPositiveInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 1;
}

export function isDocumentStatus(value: unknown): value is KnowledgeDocumentStatus {
  return DOCUMENT_STATUSES.includes(value as KnowledgeDocumentStatus);
}

export function isVersionStatus(value: unknown): value is KnowledgeVersionStatus {
  return VERSION_STATUSES.includes(value as KnowledgeVersionStatus);
}

function isReviewDecision(value: unknown): value is KnowledgeReviewDecision {
  return REVIEW_DECISIONS.includes(value as KnowledgeReviewDecision);
}

export function parseFailureCode(
  value: unknown,
): KnowledgeFailureCode | null {
  if (value === null) return null;
  if (typeof value !== "string" || !FAILURE_CODE_PATTERN.test(value)) {
    throw invalidResponse();
  }
  return KNOWN_FAILURE_CODES.has(value)
    ? (value as KnownFailureCode)
    : "UNKNOWN";
}

function isJobState(value: unknown): value is KnowledgeJobState {
  return JOB_STATES.includes(value as KnowledgeJobState);
}

function parseJob(value: unknown): KnowledgeIngestionJobSummary | null {
  if (value === null) return null;
  if (
    !isRecord(value) ||
    !hasString(value, "id") ||
    (value.kind !== "extract" && value.kind !== "ocr") ||
    !isJobState(value.state) ||
    !isNonNegativeInteger(value.attempts) ||
    !isPositiveInteger(value.max_attempts) ||
    !hasString(value, "available_at") ||
    !nullableString(value, "lease_expires_at") ||
    !nullableString(value, "last_error_code") ||
    !hasString(value, "updated_at") ||
    !isNonNegativeInteger(value.age_seconds) ||
    typeof value.attention !== "boolean"
  ) {
    throw invalidResponse();
  }
  return value as KnowledgeIngestionJobSummary;
}

export function parseVersionSummary(value: unknown): KnowledgeVersionSummary {
  if (
    !isRecord(value) ||
    !hasString(value, "id") ||
    !hasString(value, "document_id") ||
    !isPositiveInteger(value.version_number) ||
    !isVersionStatus(value.status) ||
    !hasString(value, "original_filename") ||
    !hasString(value, "mime_type") ||
    !nullableNumber(value, "size_bytes") ||
    !nullableNumber(value, "extraction_char_count") ||
    !nullableNumber(value, "extraction_byte_count") ||
    !hasString(value, "language") ||
    !isPositiveInteger(value.revision) ||
    !hasString(value, "created_by") ||
    !hasString(value, "created_at") ||
    !hasString(value, "updated_at") ||
    !hasString(value, "created_by_display_name") ||
    !nullableString(value, "academic_year") ||
    !nullableString(value, "valid_from") ||
    !nullableString(value, "valid_until") ||
    !nullableString(value, "extracted_at") ||
    !nullableString(value, "approved_at") ||
    !nullableString(value, "published_at") ||
    !nullableString(value, "superseded_at") ||
    !nullableString(value, "archived_at") ||
    !nullableString(value, "reviewed_by") ||
    !nullableString(value, "reviewed_by_display_name") ||
    !nullableString(value, "published_by") ||
    !nullableString(value, "published_by_display_name") ||
    !nullableSha256(value, "content_sha256") ||
    !nullableVersionNotes(value, "version_notes")
  ) {
    throw invalidResponse();
  }
  const failureCode = parseFailureCode(value.failure_code);
  const latestJob = parseJob(value.latest_job);
  return {
    ...(value as KnowledgeVersionSummary),
    failure_code: failureCode,
    latest_job: latestJob,
  };
}

export function parseDocumentSummary(value: unknown): KnowledgeDocumentSummary {
  if (
    !isRecord(value) ||
    !hasString(value, "id") ||
    !hasString(value, "title") ||
    !hasString(value, "category") ||
    !hasString(value, "education_unit_id") ||
    !isDocumentStatus(value.status) ||
    !isPositiveInteger(value.revision) ||
    !hasString(value, "created_by") ||
    !hasString(value, "created_at") ||
    !hasString(value, "updated_at") ||
    !nullableString(value, "archived_at") ||
    !isVersionStatus(value.latest_version_status) ||
    typeof value.has_published_version !== "boolean" ||
    !isNonNegativeInteger(value.version_count) ||
    !nullableString(value, "archive_reason") ||
    !(value.latest_review_decision === null || isReviewDecision(value.latest_review_decision))
  ) {
    throw invalidResponse();
  }
  const latestVersion = parseVersionSummary(value.latest_version);
  const publishedVersion =
    value.published_version === null
      ? null
      : parseVersionSummary(value.published_version);
  return {
    ...(value as KnowledgeDocumentSummary),
    latest_version: latestVersion,
    published_version: publishedVersion,
  };
}

function parseExtractionMedia(value: unknown): KnowledgeExtractionMedia | null {
  if (value === null || value === undefined) return null;
  if (
    !isRecord(value) ||
    !MEDIA_KINDS.includes(value.kind as KnowledgeExtractionMedia["kind"]) ||
    !MEDIA_FORMAT_VALUES.includes(
      value.format as KnowledgeExtractionMedia["format"],
    ) ||
    !isPositiveInteger(value.page_count) ||
    !(
      value.width === undefined ||
      value.width === null ||
      isPositiveInteger(value.width)
    ) ||
    !(
      value.height === undefined ||
      value.height === null ||
      isPositiveInteger(value.height)
    ) ||
    !isNonNegativeInteger(value.embedded_text_pages) ||
    !isNonNegativeInteger(value.ocr_pages) ||
    !isNonNegativeInteger(value.ocr_empty_pages)
  ) {
    throw invalidResponse();
  }
  return {
    kind: value.kind as KnowledgeExtractionMedia["kind"],
    format: value.format as KnowledgeExtractionMedia["format"],
    page_count: value.page_count,
    width: typeof value.width === "number" ? value.width : null,
    height: typeof value.height === "number" ? value.height : null,
    embedded_text_pages: value.embedded_text_pages,
    ocr_pages: value.ocr_pages,
    ocr_empty_pages: value.ocr_empty_pages,
  };
}

const DEEPSEEK_OCR_KEYS = new Set([
  "provider",
  "purpose",
  "attempts",
  "succeeded_pages",
  "input_tokens",
  "output_tokens",
]);
const NEURALWATT_OCR_REQUIRED_KEYS = new Set([
  ...DEEPSEEK_OCR_KEYS,
  "model",
  "service_tier",
  "cached_input_tokens",
  "estimated_cost_usd",
]);
const NEURALWATT_OCR_ALLOWED_KEYS = new Set([
  ...NEURALWATT_OCR_REQUIRED_KEYS,
  "energy_joules",
]);
const MAX_OCR_TOKEN_COUNT = 500_000_000;
const MAX_OCR_ENERGY_JOULES = 1_000_000;
const MAX_OCR_ESTIMATED_COST_USD = 1_000_000;
const OCR_MODEL_ALIAS = "deepseek-v4.1-flash-flex";

function hasExactKeys(
  value: Record<string, unknown>,
  required: ReadonlySet<string>,
  allowed: ReadonlySet<string> = required,
): boolean {
  const keys = Object.keys(value);
  if (keys.length < required.size) return false;
  return keys.every((key) => allowed.has(key)) &&
    [...required].every((key) => Object.prototype.hasOwnProperty.call(value, key));
}

function isBoundedNonNegativeInteger(value: unknown, maximum: number): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= 0 &&
    value <= maximum
  );
}

function isBoundedPositiveInteger(value: unknown, maximum: number): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= 1 &&
    value <= maximum
  );
}

function isFiniteBoundedNumber(value: unknown, maximum: number): value is number {
  return (
    typeof value === "number" &&
    Number.isFinite(value) &&
    value >= 0 &&
    value <= maximum
  );
}

export function parseExtractionOCR(
  value: unknown,
): KnowledgeExtractionOCR | null {
  if (value === null || value === undefined) return null;
  if (!isRecord(value) || Array.isArray(value)) throw invalidResponse();
  const provider = value.provider;
  if (provider !== "deepseek" && provider !== "neuralwatt") {
    throw invalidResponse();
  }
  if (value.purpose !== "text_recognition") throw invalidResponse();

  if (provider === "deepseek") {
    if (!hasExactKeys(value, DEEPSEEK_OCR_KEYS)) throw invalidResponse();
    if (
      !isBoundedPositiveInteger(value.attempts, 150) ||
      !isBoundedPositiveInteger(value.succeeded_pages, 50) ||
      !isBoundedNonNegativeInteger(value.input_tokens, MAX_OCR_TOKEN_COUNT) ||
      !isBoundedNonNegativeInteger(value.output_tokens, MAX_OCR_TOKEN_COUNT)
    ) {
      throw invalidResponse();
    }
    return {
      provider: "deepseek",
      purpose: "text_recognition",
      attempts: value.attempts,
      succeeded_pages: value.succeeded_pages,
      input_tokens: value.input_tokens,
      output_tokens: value.output_tokens,
    };
  }

  if (!hasExactKeys(value, NEURALWATT_OCR_REQUIRED_KEYS, NEURALWATT_OCR_ALLOWED_KEYS)) {
    throw invalidResponse();
  }
  if (
    !isBoundedPositiveInteger(value.attempts, 150) ||
    !isBoundedPositiveInteger(value.succeeded_pages, 50) ||
    !isBoundedNonNegativeInteger(value.input_tokens, MAX_OCR_TOKEN_COUNT) ||
    !isBoundedNonNegativeInteger(value.output_tokens, MAX_OCR_TOKEN_COUNT) ||
    !isBoundedNonNegativeInteger(value.cached_input_tokens, MAX_OCR_TOKEN_COUNT) ||
    value.succeeded_pages > value.attempts ||
    value.attempts > value.succeeded_pages * 3 ||
    value.cached_input_tokens > value.input_tokens ||
    value.model !== OCR_MODEL_ALIAS ||
    (value.service_tier !== "flex-10" && value.service_tier !== "flex-35") ||
    !isFiniteBoundedNumber(value.estimated_cost_usd, MAX_OCR_ESTIMATED_COST_USD) ||
    (value.energy_joules !== undefined &&
      (value.energy_joules === null ||
        !isFiniteBoundedNumber(value.energy_joules, MAX_OCR_ENERGY_JOULES)))
  ) {
    throw invalidResponse();
  }
  const result: KnowledgeExtractionOCRNeuralwatt = {
    provider: "neuralwatt",
    purpose: "text_recognition",
    attempts: value.attempts,
    succeeded_pages: value.succeeded_pages,
    input_tokens: value.input_tokens,
    output_tokens: value.output_tokens,
    model: value.model,
    service_tier: value.service_tier,
    cached_input_tokens: value.cached_input_tokens,
    estimated_cost_usd: value.estimated_cost_usd,
  };
  if (value.energy_joules !== undefined) {
    result.energy_joules = value.energy_joules as number;
  }
  return result;
}

function parseExtractionMetadata(value: unknown): KnowledgeExtractionMetadata {
  if (
    !isRecord(value) ||
    typeof value.extractor !== "string" ||
    !hasString(value, "extractor_version") ||
    !hasString(value, "content_sha256") ||
    !isNonNegativeInteger(value.extraction_char_count) ||
    !isNonNegativeInteger(value.extraction_byte_count) ||
    !Array.isArray(value.warnings) ||
    !nullableString(value, "manual_edited_by") ||
    !nullableString(value, "manual_edited_at") ||
    !nullableString(value, "latest_extraction_transition_reason") ||
    typeof value.discarded_manual_edit !== "boolean"
  ) {
    throw invalidResponse();
  }
  const warnings = value.warnings.map((warning) => {
    if (
      !isRecord(warning) ||
      !hasString(warning, "code") ||
      !hasString(warning, "message")
    ) {
      throw invalidResponse();
    }
    return {
      code: warning.code as string,
      message: warning.message as string,
    };
  });
  const extractor = KNOWN_EXTRACTORS.has(value.extractor)
    ? (value.extractor as KnowledgeExtractor)
    : "unknown";
  return {
    ...(value as KnowledgeExtractionMetadata),
    extractor,
    warnings,
    media: parseExtractionMedia(value.media),
    ocr: parseExtractionOCR(value.ocr),
  };
}

function parseReviewSummary(value: unknown): KnowledgeReviewSummary | null {
  if (value === null) return null;
  if (
    !isRecord(value) ||
    !isReviewDecision(value.decision) ||
    !hasString(value, "notes") ||
    !hasString(value, "reviewer_id") ||
    !hasString(value, "reviewer_display_name") ||
    !hasString(value, "created_at")
  ) {
    throw invalidResponse();
  }
  return value as KnowledgeReviewSummary;
}

function parseReviewHistory(value: unknown): KnowledgeReviewSummary[] {
  if (
    !Array.isArray(value) ||
    value.length > KNOWLEDGE_REVIEW_HISTORY_MAX
  ) {
    throw invalidResponse();
  }
  return value.map((review) => {
    const parsed = parseReviewSummary(review);
    if (!parsed) throw invalidResponse();
    return parsed;
  });
}

export function parseDocumentDetail(value: unknown): KnowledgeDocumentDetail {
  const summary = parseDocumentSummary(value);
  if (
    !isRecord(value) ||
    !("latest_review" in value) ||
    !("latest_extraction_metadata" in value) ||
    !("archive" in value)
  ) {
    throw invalidResponse();
  }
  const archive =
    value.archive === null
      ? null
      : (() => {
          if (
            !isRecord(value.archive) ||
            !nullableString(value.archive, "archived_by")
          ) {
            throw invalidResponse();
          }
          return { archived_by: value.archive.archived_by as string | null };
        })();
  return {
    ...summary,
    latest_review: parseReviewSummary(value.latest_review),
    latest_extraction_metadata: parseExtractionMetadata(
      value.latest_extraction_metadata,
    ),
    archive,
  };
}

export function parseVersionDetail(value: unknown): KnowledgeVersionDetail {
  const summary = parseVersionSummary(value);
  if (
    !isRecord(value) ||
    !("extraction_metadata" in value) ||
    !("last_review" in value) ||
    !("reviews" in value) ||
    !("review_count" in value) ||
    !("previous_extraction_sha256" in value) ||
    !nullableString(value, "previous_extraction_sha256") ||
    !isNonNegativeInteger(value.review_count)
  ) {
    throw invalidResponse();
  }
  const reviews = parseReviewHistory(value.reviews);
  if (value.review_count < reviews.length) throw invalidResponse();
  return {
    ...summary,
    extraction_metadata: parseExtractionMetadata(value.extraction_metadata),
    last_review: parseReviewSummary(value.last_review),
    reviews,
    review_count: value.review_count,
    previous_extraction_sha256: value.previous_extraction_sha256 as string | null,
  };
}

function readPagination(meta: unknown): Pagination {
  if (
    !isRecord(meta) ||
    !isRecord(meta.pagination) ||
    !isNonNegativeInteger(meta.pagination.limit) ||
    !isNonNegativeInteger(meta.pagination.offset) ||
    !isNonNegativeInteger(meta.pagination.total)
  ) {
    throw invalidResponse();
  }
  return {
    limit: meta.pagination.limit,
    offset: meta.pagination.offset,
    total: meta.pagination.total,
  };
}

export function parseDocumentPage(body: unknown): KnowledgeDocumentPage {
  if (!isRecord(body) || !Array.isArray(body.data) || !("meta" in body)) {
    throw invalidResponse();
  }
  const documents = body.data.map(parseDocumentSummary);
  return { documents, pagination: readPagination(body.meta) };
}

export function parseVersionPage(body: unknown): KnowledgeVersionPage {
  if (!isRecord(body) || !Array.isArray(body.data) || !("meta" in body)) {
    throw invalidResponse();
  }
  const versions = body.data.map(parseVersionSummary);
  return { versions, pagination: readPagination(body.meta) };
}

function resource(body: unknown): Record<string, unknown> {
  if (!isRecord(body) || !isRecord(body.data)) throw invalidResponse();
  return body.data;
}

export function parseIntakePolicy(body: unknown): KnowledgeIntakePolicy {
  const data = resource(body);
  if (
    !Array.isArray(data.supported_formats) ||
    data.supported_formats.length === 0 ||
    data.supported_formats.some(
      (format) =>
        typeof format !== "string" ||
        !KNOWLEDGE_FORMATS.includes(format as KnowledgeFormat),
    ) ||
    new Set(data.supported_formats).size !== data.supported_formats.length ||
    !isPositiveInteger(data.max_file_bytes) ||
    !isPositiveInteger(data.max_multipart_request_bytes) ||
    !isPositiveInteger(data.max_extraction_bytes) ||
    !isPositiveInteger(data.max_extraction_runes) ||
    !isPositiveInteger(data.max_extraction_json_bytes) ||
    !isPositiveInteger(data.extraction_default_limit) ||
    !isPositiveInteger(data.extraction_max_limit) ||
    !isPositiveInteger(data.body_read_timeout_ms) ||
    !isPositiveInteger(data.max_upload_attempts) ||
    typeof data.ocr_enabled !== "boolean" ||
    !isPositiveInteger(data.max_image_pixels) ||
    !isPositiveInteger(data.max_image_side_px) ||
    !isPositiveInteger(data.max_pdf_pages) ||
    !isPositiveInteger(data.max_ocr_pages_per_version) ||
    !isPositiveInteger(data.ocr_page_timeout_ms) ||
    !isPositiveInteger(data.ocr_job_timeout_ms) ||
    !isPositiveInteger(data.max_ocr_response_bytes)
  ) {
    throw invalidResponse();
  }
  const supportedFormats = data.supported_formats as KnowledgeFormat[];
  if (
    data.ocr_enabled !== true &&
    supportedFormats.some((format) => MEDIA_FORMATS.includes(format))
  ) {
    throw invalidResponse();
  }
  return {
    supported_formats: supportedFormats,
    max_file_bytes: data.max_file_bytes,
    max_multipart_request_bytes: data.max_multipart_request_bytes,
    max_extraction_bytes: data.max_extraction_bytes,
    max_extraction_runes: data.max_extraction_runes,
    max_extraction_json_bytes: data.max_extraction_json_bytes,
    extraction_default_limit: data.extraction_default_limit,
    extraction_max_limit: data.extraction_max_limit,
    body_read_timeout_ms: data.body_read_timeout_ms,
    max_upload_attempts: data.max_upload_attempts,
    ocr_enabled: data.ocr_enabled,
    max_image_pixels: data.max_image_pixels,
    max_image_side_px: data.max_image_side_px,
    max_pdf_pages: data.max_pdf_pages,
    max_ocr_pages_per_version: data.max_ocr_pages_per_version,
    ocr_page_timeout_ms: data.ocr_page_timeout_ms,
    ocr_job_timeout_ms: data.ocr_job_timeout_ms,
    max_ocr_response_bytes: data.max_ocr_response_bytes,
  };
}

export function parseIntakeLookup(body: unknown): KnowledgeIntakeLookup {
  const data = resource(body);
  if (
    typeof data.found !== "boolean" ||
    !(
      data.state === null ||
      data.state === "in_progress" ||
      data.state === "completed"
    ) ||
    !isNonNegativeInteger(data.attempts) ||
    data.attempts > 3 ||
    !("result" in data)
  ) {
    throw invalidResponse();
  }
  const result =
    data.result === null
      ? null
      : (() => {
          if (!isRecord(data.result)) throw invalidResponse();
          return {
            document: parseDocumentSummary(data.result.document),
            version: parseVersionSummary(data.result.version),
          };
        })();
  if (data.found && data.state === null) throw invalidResponse();
  if (!data.found && (data.state !== null || result !== null)) {
    throw invalidResponse();
  }
  if (data.state === "completed" && result === null) throw invalidResponse();
  return {
    found: data.found,
    state: data.state as KnowledgeIntakeLookup["state"],
    attempts: data.attempts,
    result,
  };
}

export function parseIntakeResult(body: unknown): {
  result: CreateKnowledgeIntakeResult;
  replayed: boolean;
} {
  const data = resource(body);
  return {
    result: {
      document: parseDocumentSummary(data.document),
      version: parseVersionSummary(data.version),
    },
    replayed: false,
  };
}

export function parseExtractionPreview(body: unknown): KnowledgeExtractionPreview {
  const data = resource(body);
  if (
    !hasString(data, "version_id") ||
    !isPositiveInteger(data.revision) ||
    !hasString(data, "content_sha256") ||
    !isNonNegativeInteger(data.offset) ||
    !isPositiveInteger(data.limit) ||
    !isNonNegativeInteger(data.total_chars) ||
    !hasString(data, "text") ||
    typeof data.has_more !== "boolean" ||
    !(data.next_offset === null || isNonNegativeInteger(data.next_offset))
  ) {
    throw invalidResponse();
  }
  return data as KnowledgeExtractionPreview;
}

export function parseExtractionUpdate(body: unknown): KnowledgeExtractionUpdateResult {
  const data = resource(body);
  return {
    version: parseVersionSummary(data.version),
    previous_sha256: data.previous_sha256 as string | null,
    content_sha256: data.content_sha256 as string,
    reason: data.reason as string,
  };
}

export function parseReviewResult(body: unknown): KnowledgeReviewResult {
  const data = resource(body);
  const review = parseReviewSummary(data.review);
  if (!review) throw invalidResponse();
  return { version: parseVersionSummary(data.version), review };
}

export function parseVersionResult(body: unknown): KnowledgeVersionResult {
  const data = resource(body);
  return {
    version: parseVersionSummary(data.version),
    published_version:
      data.published_version === null
        ? null
        : parseVersionSummary(data.published_version),
  };
}

export function parseReprocessResult(body: unknown): KnowledgeReprocessResult {
  const data = resource(body);
  const job = parseJob(data.job);
  if (!job) throw invalidResponse();
  return {
    version: parseVersionSummary(data.version),
    discarded_manual_edit: data.discarded_manual_edit === true,
    job,
  };
}

export function parseArchiveResult(body: unknown): KnowledgeArchiveResult {
  const data = resource(body);
  if (
    !Array.isArray(data.archived_version_ids) ||
    !Array.isArray(data.cancelled_job_ids) ||
    !hasString(data, "archive_reason")
  ) {
    throw invalidResponse();
  }
  return {
    document: parseDocumentSummary(data.document),
    archived_version_ids: data.archived_version_ids as string[],
    cancelled_job_ids: data.cancelled_job_ids as string[],
    archive_reason: data.archive_reason as string,
  };
}

function dateOnlyToISO(value: string, endOfDay = false): string {
  return `${value}T${endOfDay ? "23:59:59" : "00:00:00"}Z`;
}

function appendUploadFields(
  form: FormData,
  input: KnowledgeUploadInput | KnowledgeVersionUploadInput,
) {
  if (input.language) form.set("language", input.language);
  if (input.academicYear) form.set("academic_year", input.academicYear);
  if (input.validFrom) form.set("valid_from", dateOnlyToISO(input.validFrom));
  if (input.validUntil) {
    form.set("valid_until", dateOnlyToISO(input.validUntil, true));
  }
  const notes = input.versionNotes?.trim();
  if (notes) form.set("version_notes", notes);
}

/**
 * Converts one XHR upload progress event into exact byte data. A percentage
 * exists only when the browser marks the total as computable.
 */
export function uploadProgressFromEvent(event: {
  loaded: number;
  total: number;
  lengthComputable: boolean;
}): UploadProgress {
  const known =
    Boolean(event.lengthComputable) &&
    Number.isFinite(event.total) &&
    event.total > 0;
  const total = known ? event.total : null;
  const rawLoaded =
    Number.isFinite(event.loaded) && event.loaded > 0 ? event.loaded : 0;
  const loaded = total === null ? rawLoaded : Math.min(rawLoaded, total);
  return {
    loaded,
    total,
    lengthComputable: known,
    percent:
      total === null
        ? null
        : Math.max(0, Math.min(100, Math.round((loaded / total) * 100))),
  };
}

/**
 * Meaningful screen-reader milestones: 0, 25, 50, 75, 100. The visual meter
 * follows every event, but the live region changes only when this bucket does.
 */
export function uploadAnnouncementBucket(
  progress: UploadProgress,
): number | null {
  if (progress.percent === null) return null;
  return Math.min(100, Math.floor(progress.percent / 25) * 25);
}

function abortUploadError(): Error {
  const error = new Error("Unggahan dibatalkan.");
  error.name = "AbortError";
  return error;
}

function timeoutUploadError(): Error {
  const error = new Error("Unggahan melewati batas waktu.");
  error.name = "TimeoutError";
  return error;
}

function headersFromRaw(raw: string): Headers {
  const headers = new Headers();
  for (const line of raw.split(/[\r\n]+/u)) {
    const separator = line.indexOf(":");
    if (separator <= 0) continue;
    headers.append(
      line.slice(0, separator).trim().toLowerCase(),
      line.slice(separator + 1).trim(),
    );
  }
  return headers;
}

function uploadErrorFromXhr(
  status: number,
  text: string,
  headers: Headers,
): ApiError {
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    // Non-JSON error body; fall back to the status code.
  }
  const error =
    isRecord(body) && isRecord(body.error) ? body.error : {};
  const details = isRecord(error.details) ? error.details : undefined;
  return new ApiError(
    typeof error.message === "string"
      ? error.message
      : `Permintaan gagal (${status})`,
    status,
    typeof error.code === "string" ? error.code : "UNKNOWN",
    typeof error.request_id === "string" ? error.request_id : undefined,
    details,
    headers,
  );
}

/**
 * Streams one multipart request through XHR so the browser reports actual
 * uploaded bytes. Content-Type is intentionally unset: the browser supplies
 * `multipart/form-data; boundary=...`. The K7 BFF still receives the same
 * headers, body shape, idempotency key, attempt, and replay header.
 */
async function uploadMultipart(
  path: string,
  form: FormData,
  options: UploadAttemptOptions,
): Promise<{ body: unknown; replayed: boolean }> {
  const createXhr =
    options.createXhr ??
    (() => {
      if (typeof XMLHttpRequest === "undefined") {
        throw new Error("XMLHttpRequest tidak tersedia.");
      }
      return new XMLHttpRequest();
    });
  const xhr = createXhr();

  return await new Promise((resolve, reject) => {
    let settled = false;
    let onAbort = () => {};
    const finish = (action: () => void) => {
      if (settled) return;
      settled = true;
      options.signal?.removeEventListener("abort", onAbort);
      action();
    };

    if (options.signal?.aborted) {
      finish(() => reject(abortUploadError()));
      return;
    }

    onAbort = () => {
      try {
        xhr.abort();
      } catch {
        finish(() => reject(abortUploadError()));
      }
    };
    options.signal?.addEventListener("abort", onAbort, { once: true });

    try {
      xhr.open("POST", apiUrl(path), true);
      xhr.withCredentials = true;
      xhr.timeout = options.timeoutMs ?? KNOWLEDGE_UPLOAD_TIMEOUT_MS;
      xhr.setRequestHeader("Accept", "application/json");
      xhr.setRequestHeader("Idempotency-Key", options.idempotencyKey);
      xhr.setRequestHeader(
        "Knowledge-Upload-Attempt",
        String(options.attempt),
      );

      xhr.upload.onprogress = (event) => {
        if (settled) return;
        options.onProgress?.(uploadProgressFromEvent(event));
      };

      xhr.onload = () => {
        const headers = headersFromRaw(xhr.getAllResponseHeaders());
        if (xhr.status >= 200 && xhr.status < 300) {
          let body: unknown;
          try {
            body = JSON.parse(xhr.responseText);
          } catch {
            finish(() =>
              reject(
                new ApiError(
                  "Respons pengetahuan tidak valid.",
                  502,
                  "INVALID_RESPONSE",
                  undefined,
                  undefined,
                  headers,
                ),
              ),
            );
            return;
          }
          finish(() =>
            resolve({
              body,
              replayed:
                headers.get("x-idempotency-replay") === "true",
            }),
          );
          return;
        }
        finish(() =>
          reject(uploadErrorFromXhr(xhr.status, xhr.responseText, headers)),
        );
      };

      xhr.onerror = () =>
        finish(() => reject(new TypeError("Network request failed")));
      xhr.ontimeout = () =>
        finish(() => reject(timeoutUploadError()));
      xhr.onabort = () => finish(() => reject(abortUploadError()));

      xhr.send(form);
    } catch (error) {
      finish(() => reject(error));
    }
  });
}

/** Operation 3: create a document and version 1 from multipart FormData. */
export async function uploadDocument(
  input: KnowledgeUploadInput,
  options: UploadAttemptOptions,
): Promise<{ result: CreateKnowledgeIntakeResult; replayed: boolean }> {
  const form = new FormData();
  form.set("file", input.file);
  if (input.title) form.set("title", input.title);
  if (input.educationUnitId) form.set("education_unit_id", input.educationUnitId);
  if (input.category) form.set("category", input.category);
  appendUploadFields(form, input);

  const { body, replayed } = await uploadMultipart(
    endpoints.knowledge.documents,
    form,
    options,
  );
  return { ...parseIntakeResult(body), replayed };
}

/** Operation 7: add a new source version to an existing document. */
export async function uploadVersion(
  documentId: string,
  input: KnowledgeVersionUploadInput,
  options: UploadAttemptOptions,
): Promise<{ result: CreateKnowledgeIntakeResult; replayed: boolean }> {
  const form = new FormData();
  form.set("file", input.file);
  appendUploadFields(form, input);

  const { body, replayed } = await uploadMultipart(
    endpoints.knowledge.versions(documentId),
    form,
    options,
  );
  return { ...parseIntakeResult(body), replayed };
}

/** Operation 1: server-authoritative intake policy. */
export async function getIntakePolicy(
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeIntakePolicy> {
  return parseIntakePolicy(
    await apiFetchUnknown(endpoints.knowledge.intakePolicy, { signal }),
  );
}

/** Operation 2: server-authoritative ambiguous-upload lookup. */
export async function lookupIntake(
  idempotencyKey: string,
  operation: "create_document" | "create_version",
  documentId?: string,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeIntakeLookup> {
  const query = new URLSearchParams({ operation });
  if (operation === "create_version" && documentId) {
    query.set("document_id", documentId);
  }
  return parseIntakeLookup(
    await apiFetchUnknown(
      `${endpoints.knowledge.intakeLookup(idempotencyKey)}?${query.toString()}`,
      { signal },
    ),
  );
}

type DocumentListParams = {
  limit?: number;
  offset?: number;
  status?: KnowledgeDocumentStatus;
  latestVersionStatus?: KnowledgeVersionStatus;
  latestReviewDecision?: KnowledgeReviewDecision | null;
  hasPublishedVersion?: boolean;
  jobAttention?: boolean;
  educationUnitId?: string;
  category?: string;
  q?: string;
};

function documentSearch(params: DocumentListParams): string {
  const query = new URLSearchParams();
  query.set("limit", String(params.limit ?? 50));
  query.set("offset", String(params.offset ?? 0));
  if (params.status) query.set("status", params.status);
  if (params.latestVersionStatus) {
    query.set("latest_version_status", params.latestVersionStatus);
  }
  if (params.latestReviewDecision) {
    query.set("latest_review_decision", params.latestReviewDecision);
  }
  if (params.hasPublishedVersion !== undefined) {
    query.set("has_published_version", String(params.hasPublishedVersion));
  }
  if (params.jobAttention) query.set("job_attention", "true");
  if (params.educationUnitId) {
    query.set("education_unit_id", params.educationUnitId);
  }
  if (params.category) query.set("category", params.category);
  if (params.q) query.set("q", params.q);
  return query.toString();
}

/** Operation 4: document page with retrieval and workflow filters. */
export async function listDocuments(
  params: DocumentListParams = {},
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeDocumentPage> {
  return parseDocumentPage(
    await apiFetchUnknown(
      `${endpoints.knowledge.documents}?${documentSearch(params)}`,
      { signal },
    ),
  );
}

/** Operation 5: complete document detail. */
export async function getDocument(
  id: string,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeDocumentDetail> {
  return parseDocumentDetail(
    resource(await apiFetchUnknown(endpoints.knowledge.document(id), { signal })),
  );
}

/** Operation 6: version page, newest first. */
export async function listVersions(
  id: string,
  params: { limit?: number; offset?: number; status?: KnowledgeVersionStatus } = {},
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeVersionPage> {
  const query = new URLSearchParams({
    limit: String(params.limit ?? 100),
    offset: String(params.offset ?? 0),
  });
  if (params.status) query.set("status", params.status);
  return parseVersionPage(
    await apiFetchUnknown(
      `${endpoints.knowledge.versions(id)}?${query.toString()}`,
      { signal },
    ),
  );
}

/** Operation 8: complete version workflow state. */
export async function getVersion(
  id: string,
  versionId: string,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeVersionDetail> {
  return parseVersionDetail(
    resource(
      await apiFetchUnknown(endpoints.knowledge.version(id, versionId), {
        signal,
      }),
    ),
  );
}

/** Operation 9: code-point window of the current extraction. */
export async function getExtraction(
  id: string,
  versionId: string,
  params: { offset?: number; limit?: number } = {},
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeExtractionPreview> {
  const query = new URLSearchParams();
  if (params.offset !== undefined) query.set("offset", String(params.offset));
  if (params.limit !== undefined) query.set("limit", String(params.limit));
  const suffix = query.size > 0 ? `?${query.toString()}` : "";
  return parseExtractionPreview(
    await apiFetchUnknown(
      `${endpoints.knowledge.extraction(id, versionId)}${suffix}`,
      { signal },
    ),
  );
}

export type UpdateExtractionInput = {
  expected_revision: number;
  text: string;
  reason: string;
};

/** Operation 10: replace the current extraction with an audited correction. */
export async function updateExtraction(
  id: string,
  versionId: string,
  input: UpdateExtractionInput,
  signal = AbortSignal.timeout(KNOWLEDGE_UPLOAD_TIMEOUT_MS),
): Promise<KnowledgeExtractionUpdateResult> {
  return parseExtractionUpdate(
    await apiFetchUnknown(endpoints.knowledge.extraction(id, versionId), {
      method: "PUT",
      body: JSON.stringify(input),
      signal,
    }),
  );
}

export type ReviewInput = {
  expected_revision: number;
  decision: KnowledgeReviewDecision;
  notes?: string;
};

/** Operation 11: approve, request changes, or reject a version. */
export async function reviewVersion(
  id: string,
  versionId: string,
  input: ReviewInput,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeReviewResult> {
  return parseReviewResult(
    await apiFetchUnknown(endpoints.knowledge.review(id, versionId), {
      method: "POST",
      body: JSON.stringify(input),
      signal,
    }),
  );
}

export type PublishInput = {
  expected_revision: number;
  valid_from?: string | null;
  valid_until?: string | null;
};

/** Operation 12: explicit atomic publish. */
export async function publishVersion(
  id: string,
  versionId: string,
  input: PublishInput,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeVersionResult> {
  return parseVersionResult(
    await apiFetchUnknown(endpoints.knowledge.publish(id, versionId), {
      method: "POST",
      body: JSON.stringify(input),
      signal,
    }),
  );
}

/** Operation 13: re-read the retained source and enqueue one job. */
export async function reprocessVersion(
  id: string,
  versionId: string,
  expectedRevision: number,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeReprocessResult> {
  return parseReprocessResult(
    await apiFetchUnknown(endpoints.knowledge.reprocess(id, versionId), {
      method: "POST",
      body: JSON.stringify({ expected_revision: expectedRevision }),
      signal,
    }),
  );
}

/** Operation 14: authorized binary source download. */
export async function downloadSource(
  id: string,
  versionId: string,
  signal = AbortSignal.timeout(KNOWLEDGE_UPLOAD_TIMEOUT_MS),
) {
  return apiDownload(endpoints.knowledge.source(id, versionId), { signal });
}

export type ArchiveInput = {
  expected_revision: number;
  reason: string;
};

/** Operation 15: terminal archive using knowledge.publish. */
export async function archiveDocument(
  id: string,
  input: ArchiveInput,
  signal = AbortSignal.timeout(KNOWLEDGE_READ_TIMEOUT_MS),
): Promise<KnowledgeArchiveResult> {
  return parseArchiveResult(
    await apiFetchUnknown(endpoints.knowledge.archive(id), {
      method: "POST",
      body: JSON.stringify(input),
      signal,
    }),
  );
}

async function apiFetchUnknown(
  path: string,
  init: RequestInit = {},
): Promise<unknown> {
  return (await apiRequest<unknown>(path, init)).data;
}

/* -------------------------------------------------------------------------- */
/* Upload ambiguity controller                                                */
/* -------------------------------------------------------------------------- */

export type UploadPhase =
  | "idle"
  | "uploading"
  | "checking"
  | "retry_ready"
  | "confirmed"
  | "exhausted";

export type UploadRecoveryState = {
  attempt: number;
  phase: UploadPhase;
  maxAttempts: number;
};

export type UploadRecoveryEvent =
  | { type: "start" }
  | { type: "ambiguous" }
  | { type: "lookup_in_progress" }
  | { type: "lookup_completed" }
  | { type: "lookup_not_found" }
  | { type: "lookup_error" }
  | { type: "reset" };

export function initialUploadRecovery(maxAttempts = 3): UploadRecoveryState {
  return { attempt: 0, phase: "idle", maxAttempts };
}

/**
 * Lookup-before-retry controller. A POST attempt can start only from idle or
 * after a negative queue lookup (`retry_ready`), and never past the attempt
 * ceiling. Three unconfirmed attempts become terminal `exhausted`.
 */
export function uploadRecoveryNext(
  state: UploadRecoveryState,
  event: UploadRecoveryEvent,
): UploadRecoveryState {
  switch (event.type) {
    case "start":
      if (
        state.attempt >= state.maxAttempts ||
        (state.phase !== "idle" && state.phase !== "retry_ready")
      ) {
        return state;
      }
      return { ...state, attempt: state.attempt + 1, phase: "uploading" };
    case "ambiguous":
      return { ...state, phase: "checking" };
    case "lookup_in_progress":
      return { ...state, phase: "checking" };
    case "lookup_completed":
      return { ...state, phase: "confirmed" };
    case "lookup_not_found":
      return state.attempt >= state.maxAttempts
        ? { ...state, phase: "exhausted" }
        : { ...state, phase: "retry_ready" };
    case "lookup_error":
      return { ...state, phase: "checking" };
    case "reset":
      return initialUploadRecovery(state.maxAttempts);
  }
}

export function canRetryUpload(state: UploadRecoveryState): boolean {
  return state.phase === "retry_ready" && state.attempt < state.maxAttempts;
}

export function retryDisabledReason(state: UploadRecoveryState): string | null {
  if (state.phase === "exhausted") {
    return "Percobaan unggah sudah mencapai batas tiga kali. Hubungi administrator.";
  }
  if (state.phase === "checking") {
    return "Retry nonaktif sampai queue lookup selesai.";
  }
  if (state.phase === "confirmed") {
    return "Unggahan sudah dikonfirmasi. Tidak perlu mengirim ulang.";
  }
  return null;
}

export type UploadFailure =
  | { kind: "ambiguous" }
  | { kind: "in_progress" }
  | { kind: "exhausted" }
  | { kind: "fatal"; error: unknown };

/**
 * A timeout, network failure, or 5xx may have committed the upload. 409
 * IDEMPOTENCY_IN_PROGRESS is also unresolved but is not a transport failure.
 */
export function classifyUploadFailure(error: unknown): UploadFailure {
  if (error instanceof ApiError) {
    if (error.code === "IDEMPOTENCY_IN_PROGRESS") {
      return { kind: "in_progress" };
    }
    if (error.code === "UPLOAD_ATTEMPTS_EXHAUSTED") {
      return { kind: "exhausted" };
    }
    if (error.status === 408 || error.status >= 500) {
      return { kind: "ambiguous" };
    }
    return { kind: "fatal", error };
  }
  return { kind: "ambiguous" };
}

/* -------------------------------------------------------------------------- */
/* Status, attention, and permission helpers                                  */
/* -------------------------------------------------------------------------- */

const ATTENTION_VERSION_STATUSES: readonly KnowledgeVersionStatus[] = [
  "processing",
  "pending_review",
  "approved",
  "failed",
];

/**
 * Document status answers retrieval; latest_version_status answers workflow.
 * A published document with a newer failed/pending/processing version needs
 * attention while its published content stays active.
 */
export function documentNeedsAttention(
  document: Pick<
    KnowledgeDocumentSummary,
    "status" | "latest_version_status" | "has_published_version"
  >,
): boolean {
  if (document.status === "archived") return false;
  if (document.has_published_version) {
    return ATTENTION_VERSION_STATUSES.includes(document.latest_version_status);
  }
  return document.latest_version_status === "failed";
}

export function workflowAttentionLabel(
  document: Pick<
    KnowledgeDocumentSummary,
    "latest_version_status" | "latest_review_decision"
  >,
): string {
  switch (document.latest_version_status) {
    case "processing":
      return "Versi baru Diproses";
    case "pending_review":
      return document.latest_review_decision === "changes_requested"
        ? "Versi baru Perlu koreksi"
        : "Versi baru Menunggu tinjauan";
    case "approved":
      return "Versi baru Disetujui";
    case "failed":
      return "Versi baru Gagal";
    default:
      return "Tidak perlu tindakan";
  }
}

export function hasPermission(
  permissions: readonly Permission[],
  permission: Permission,
): boolean {
  return permissions.includes(permission);
}

export type KnowledgeUnit = { id: string; name: string };

export type KnowledgeRoleScope = {
  role_key: string;
  scope_type: string;
  education_unit_ids?: string[];
  permissions: readonly string[];
};

export type KnowledgeCreateScope = {
  allUnits: boolean;
  unitIds: string[];
  allowed: boolean;
};

/** Mirrors the server unit scope for one knowledge permission. */
export function knowledgePermissionScope(
  roles: readonly KnowledgeRoleScope[],
  permission: Permission,
): KnowledgeCreateScope {
  let allUnits = false;
  const unitIds = new Set<string>();
  for (const role of roles) {
    if (!role.permissions.includes(permission)) continue;
    if (role.scope_type === "all_units") {
      allUnits = true;
    } else if (
      role.scope_type === "selected_units" ||
      role.scope_type === "unit"
    ) {
      for (const id of role.education_unit_ids ?? []) unitIds.add(id);
    }
  }
  return {
    allUnits,
    unitIds: Array.from(unitIds),
    allowed: allUnits || unitIds.size > 0,
  };
}

/** Mirrors the server unit scope for the create/reprocess permission. */
export function knowledgeCreateScope(
  roles: readonly KnowledgeRoleScope[],
): KnowledgeCreateScope {
  return knowledgePermissionScope(roles, "knowledge.create");
}

/** Same unit-scope rule as Go's Principal.AllowsUnit. */
export function hasKnowledgeUnitPermission(
  roles: readonly KnowledgeRoleScope[],
  permission: Permission,
  unitId: string,
): boolean {
  const scope = knowledgePermissionScope(roles, permission);
  return scope.allUnits || scope.unitIds.includes(unitId);
}

/** Extraction corrections are accepted only in these version states. */
export function knowledgeExtractionEditable(
  status: KnowledgeVersionStatus,
): boolean {
  return status === "pending_review" || status === "approved";
}

export type KnowledgeUploadFingerprintInput = {
  operation: "create_document" | "create_version";
  documentId?: string;
  file: { name: string; size: number; lastModified: number; type: string };
  title?: string;
  educationUnitId?: string;
  category?: string;
  language?: string;
  academicYear?: string;
  validFrom?: string;
  validUntil?: string;
  versionNotes?: string;
};

/**
 * Identity of the multipart request that an idempotency key was minted for.
 * Mirrors the server fingerprint inputs available in the browser so a changed
 * source or metadata never reuses an old key.
 */
export function knowledgeUploadFingerprint(
  input: KnowledgeUploadFingerprintInput,
): string {
  const shared = [
    input.language ?? "",
    input.academicYear?.trim() ?? "",
    input.validFrom ?? "",
    input.validUntil ?? "",
    input.versionNotes?.trim() ?? "",
    input.file.name,
    input.file.type,
  ];
  const metadata =
    input.operation === "create_version"
      ? [input.documentId ?? "", ...shared]
      : [
          input.title?.trim() ?? "",
          input.educationUnitId ?? "",
          input.category?.trim() ?? "",
          ...shared,
        ];
  return JSON.stringify([
    input.operation,
    input.file.size,
    input.file.lastModified,
    ...metadata,
  ]);
}

export function creatableKnowledgeUnits(
  roles: readonly KnowledgeRoleScope[],
  units: KnowledgeUnit[],
): KnowledgeUnit[] {
  const scope = knowledgeCreateScope(roles);
  return scope.allUnits
    ? units
    : units.filter((unit) => scope.unitIds.includes(unit.id));
}
