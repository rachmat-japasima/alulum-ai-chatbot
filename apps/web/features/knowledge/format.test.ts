import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError } from "../../lib/api/client.ts";
import {
  acceptForFormats,
  failureCopy,
  formatOcrEnergy,
  formatOcrEstimatedCostUsd,
  formatOcrTokenCount,
  formatStrip,
  imageDimensionError,
  isNonReprocessableFailureCode,
  knowledgeErrorCopy,
  knownFailureCopy,
  supportedFormatsDescription,
  uploadFormatHelper,
  validateUploadFile,
  warningCopy,
} from "./format.ts";
import {
  extractionMedia,
  extractionOcr,
  FALLBACK_POLICY,
  normalizeIntakePolicy,
  ocrProviderDisplayName,
  ocrProviderLabel,
  ocrServiceTierLabel,
  versionExtractorLabel,
  versionIsImage,
  versionIsPdf,
  versionUsesOcr,
} from "./media-types.ts";

const KNOWN_CODES = [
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
] as const;

const EXPECTED_COPY: Record<string, { title: string; action: string }> = {
  PDF_ENCRYPTED: {
    title: "PDF terkunci kata sandi",
    action: "Unggah PDF tanpa kata sandi atau proteksi.",
  },
  PDF_CORRUPT: {
    title: "PDF rusak atau tidak valid",
    action: "Unggah ulang PDF yang dapat dibuka di pembaca PDF.",
  },
  PDF_PAGE_LIMIT: {
    title: "PDF melebihi batas halaman",
    action: "Unggah PDF maksimal 50 halaman.",
  },
  PDF_TOOL_FAILED: {
    title: "Alat PDF gagal memproses berkas",
    action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
  },
  PDF_RENDER_FAILED: {
    title: "Halaman PDF tidak dapat dirender",
    action: "Proses ulang atau unggah PDF dengan kualitas lebih baik.",
  },
  IMAGE_PIXEL_LIMIT: {
    title: "Resolusi gambar terlalu besar",
    action:
      "Perkecil gambar agar maksimal 40 megapiksel dan sisi terpanjang 8192 piksel.",
  },
  IMAGE_DECODE_ERROR: {
    title: "Gambar tidak dapat dibaca",
    action: "Unggah gambar PNG, JPG, atau WebP yang valid.",
  },
  OCR_DISABLED: {
    title: "Layanan OCR sedang tidak aktif",
    action: "Hubungi administrator sistem atau unggah berkas teks.",
  },
  OCR_TIMEOUT: {
    title: "Waktu proses OCR habis",
    action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
  },
  OCR_RATE_LIMITED: {
    title: "Layanan OCR sedang sibuk",
    action: "Coba proses ulang beberapa saat lagi.",
  },
  OCR_UPSTREAM_UNAVAILABLE: {
    title: "Layanan OCR sementara tidak tersedia",
    action: "Coba proses ulang beberapa saat lagi.",
  },
  OCR_AUTH_FAILED: {
    title: "Konfigurasi layanan OCR bermasalah",
    action: "Hubungi administrator sistem; jangan unggah ulang berulang kali.",
  },
  OCR_CONTENT_BLOCKED: {
    title: "Konten halaman ditolak layanan OCR",
    action: "Periksa halaman atau unggah sumber teks pengganti.",
  },
  OCR_REQUEST_REJECTED: {
    title: "Halaman ditolak layanan OCR",
    action: "Unggah ulang berkas atau gunakan sumber teks.",
  },
  OCR_RESPONSE_INVALID: {
    title: "Respons layanan OCR tidak valid",
    action: "Proses ulang. Jika berulang, hubungi administrator sistem.",
  },
  OCR_RESPONSE_TOO_LARGE: {
    title: "Respons layanan OCR terlalu besar",
    action: "Pecah berkas menjadi bagian lebih kecil atau unggah sumber teks.",
  },
  OCR_TEXT_TRUNCATED: {
    title: "Teks OCR terpotong",
    action: "Pecah berkas menjadi bagian lebih kecil lalu unggah ulang.",
  },
  OCR_JOB_TIMEOUT: {
    title: "Waktu proses OCR total habis",
    action: "Pecah berkas atau unggah sumber yang lebih ringan.",
  },
  OCR_TIER_MISMATCH: {
    title: "Tier layanan OCR tidak sesuai",
    action:
      "Permintaan dihentikan untuk mencegah biaya di luar kesepakatan. Hubungi administrator sistem sebelum memproses ulang.",
  },
  OCR_COST_LIMIT: {
    title: "Batas biaya OCR tercapai",
    action:
      "Batas biaya OCR tercapai atau belum dapat diverifikasi. Hubungi administrator sistem; berkas tidak dikirim ke penyedia.",
  },
};

test("failureCopy covers all 26 approved codes and generic fallback", () => {
  for (const code of KNOWN_CODES) {
    const copy = failureCopy(code);
    assert.ok(copy.title.length > 0, `${code} must have a title`);
    assert.ok(copy.action.length > 0, `${code} must have an action`);
    if (EXPECTED_COPY[code]) {
      assert.deepEqual(copy, EXPECTED_COPY[code], code);
    }
  }
  const generic = {
    title: "Pemrosesan gagal",
    action: "Proses ulang atau unggah berkas pengganti.",
  };
  assert.deepEqual(failureCopy(null), generic);
  assert.deepEqual(failureCopy("UNKNOWN"), generic);
  assert.deepEqual(failureCopy("FUTURE_CODE" as never), generic);
});

test("knownFailureCopy returns titles only for the 26-code vocabulary", () => {
  assert.equal(knownFailureCopy("UNSUPPORTED_FILE_TYPE"), null);
  assert.equal(knownFailureCopy("FILE_TOO_LARGE"), null);
  assert.equal(knownFailureCopy("REVISION_CONFLICT"), null);
  assert.equal(knownFailureCopy("INVALID_FILE_ENCODING"), null);
  assert.equal(knownFailureCopy("UNKNOWN"), null);
  assert.equal(knownFailureCopy(null), null);
  assert.equal(
    knownFailureCopy("IMAGE_PIXEL_LIMIT")?.title,
    "Resolusi gambar terlalu besar",
  );
  assert.equal(
    knownFailureCopy("OCR_TIMEOUT")?.title,
    "Waktu proses OCR habis",
  );
});

test("knowledgeErrorCopy covers new upload and preview errors", () => {
  assert.equal(
    knowledgeErrorCopy(
      new ApiError("x", 422, "IMAGE_PIXEL_LIMIT", undefined, {
        max_pixels: 40_000_000,
        max_side_px: 8192,
      }),
    ),
    "Dimensi gambar melebihi batas (40000000 piksel total, sisi maksimal 8192 px). Perkecil gambar lalu unggah ulang.",
  );
  assert.equal(
    knowledgeErrorCopy(new ApiError("x", 422, "IMAGE_PIXEL_LIMIT")),
    "Dimensi gambar terlalu besar. Perkecil gambar lalu unggah ulang.",
  );
  assert.equal(
    knowledgeErrorCopy(new ApiError("x", 415, "PREVIEW_NOT_SUPPORTED")),
    "Pratinjau gambar tidak tersedia untuk format ini. Unduh berkas sumber untuk membukanya.",
  );
  assert.equal(
    knowledgeErrorCopy(new ApiError("x", 422, "UNSUPPORTED_FILE_TYPE")),
    "Format berkas tidak didukung. Gunakan salah satu format yang tertera pada halaman unggah.",
  );
  assert.equal(
    knowledgeErrorCopy(new ApiError("x", 422, "IMAGE_DECODE_ERROR")),
    "Gambar tidak dapat dibaca. Unggah gambar PNG, JPG, atau WebP yang valid.",
  );
  assert.equal(
    knowledgeErrorCopy(new ApiError("x", 413, "FILE_TOO_LARGE")),
    "Berkas sumber terlalu besar.",
  );
});

test("dynamic format labels, strip, helper, and accept follow the policy", () => {
  const full = normalizeIntakePolicy({
    ...FALLBACK_POLICY,
    supported_formats: [
      "txt",
      "md",
      "csv",
      "docx",
      "png",
      "jpg",
      "jpeg",
      "webp",
      "pdf",
    ],
    ocr_enabled: true,
  })!;
  assert.equal(
    formatStrip(full.supported_formats),
    "TXT · MD · CSV · DOCX · PNG · JPG · WEBP · PDF",
  );
  assert.equal(
    acceptForFormats(full.supported_formats),
    ".txt,.md,.csv,.docx,.png,.jpg,.jpeg,.webp,.pdf",
  );
  assert.equal(
    supportedFormatsDescription(full.supported_formats),
    "Format yang tersedia: TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF.",
  );
  assert.equal(
    uploadFormatHelper(full),
    "TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF · maks 25 MB",
  );

  const textOnly = normalizeIntakePolicy({
    ...FALLBACK_POLICY,
    supported_formats: ["txt", "md", "csv", "docx", "pdf"],
    ocr_enabled: false,
  })!;
  assert.deepEqual(textOnly.supported_formats, ["txt", "md", "csv", "docx"]);
  assert.equal(formatStrip(textOnly.supported_formats), "TXT · MD · CSV · DOCX");
  assert.equal(
    acceptForFormats(textOnly.supported_formats),
    ".txt,.md,.csv,.docx",
  );
});

test("validateUploadFile uses extension, alias, size, and dynamic copy", () => {
  const full = normalizeIntakePolicy({
    ...FALLBACK_POLICY,
    supported_formats: [
      "txt",
      "md",
      "csv",
      "docx",
      "png",
      "jpg",
      "jpeg",
      "webp",
      "pdf",
    ],
    ocr_enabled: true,
  })!;
  assert.equal(
    validateUploadFile(
      new File(["x"], "scan.pdf", { type: "application/pdf" }),
      full,
    ),
    null,
  );
  assert.equal(
    validateUploadFile(
      new File(["x"], "foto.JPEG", { type: "image/jpeg" }),
      full,
    ),
    null,
  );
  assert.equal(
    validateUploadFile(new File(["x"], "doc.xlsx"), full),
    "Format berkas tidak didukung. Gunakan: TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF.",
  );
  const textOnly = normalizeIntakePolicy({
    ...FALLBACK_POLICY,
    supported_formats: ["txt", "md", "csv", "docx"],
    ocr_enabled: false,
  })!;
  assert.equal(
    validateUploadFile(new File(["x"], "scan.pdf"), textOnly),
    "Format berkas tidak didukung. Gunakan: TXT, MD, CSV, DOCX.",
  );
  assert.equal(
    validateUploadFile(new File(["x".repeat(25_000_001)], "big.txt"), full),
    "Ukuran berkas melebihi 23,8 MB.",
  );
  assert.equal(validateUploadFile(new File(["x"], "scan.pdf"), null), null);
});

test("image dimension limits and warning copy match approved strings", () => {
  const limits = { max_image_pixels: 40_000_000, max_image_side_px: 8192 };
  assert.equal(imageDimensionError(2000, 2000, limits), null);
  assert.equal(
    imageDimensionError(9000, 100, limits),
    "Dimensi gambar melebihi batas (40000000 piksel total, sisi maksimal 8192 px). Perkecil gambar lalu unggah ulang.",
  );
  assert.equal(
    warningCopy({
      code: "OCR_EMPTY_PAGE",
      message: "OCR_EMPTY_PAGE halaman 3",
    }),
    "Halaman 3: tidak ada teks terdeteksi. Periksa gambar sumber.",
  );
  assert.equal(
    warningCopy({ code: "OCR_PAGE_TIMEOUT", message: "page 5 timeout" }, 30),
    "Halaman 5: OCR melewati batas waktu 30 detik.",
  );
  assert.equal(
    warningCopy({ code: "OCR_PAGE_TIMEOUT", message: "page 5 timeout" }, 360),
    "Halaman 5: OCR melewati batas waktu 360 detik.",
  );
  assert.equal(
    warningCopy({ code: "OCR_PAGE_TIMEOUT", message: "page 5 timeout" }),
    "Halaman 5: OCR melewati batas waktu layanan.",
  );
  assert.equal(
    warningCopy({ code: "OCR_TIMEOUT", message: "page 2 timeout" }, 0),
    "Halaman 2: OCR melewati batas waktu layanan.",
  );
  assert.equal(
    warningCopy({ code: "DATE", message: "Pesan khusus." }),
    "Pesan khusus.",
  );
});

test("extraction helpers read Forge media/OCR metadata safely", () => {
  const metadata = {
    extractor: "pdf-v1" as const,
    extractor_version: "1",
    content_sha256: "a".repeat(64),
    extraction_char_count: 10,
    extraction_byte_count: 10,
    warnings: [],
    manual_edited_by: null,
    manual_edited_at: null,
    latest_extraction_transition_reason: null,
    discarded_manual_edit: false,
    media: {
      kind: "pdf" as const,
      format: "pdf" as const,
      page_count: 4,
      width: null,
      height: null,
      embedded_text_pages: 3,
      ocr_pages: 1,
      ocr_empty_pages: 0,
    },
    ocr: {
      provider: "deepseek" as const,
      purpose: "text_recognition" as const,
      attempts: 1,
      succeeded_pages: 1,
      input_tokens: 10,
      output_tokens: 5,
    },
  };
  assert.equal(extractionMedia(metadata)?.page_count, 4);
  assert.equal(extractionOcr(metadata)?.succeeded_pages, 1);
  const version = {
    mime_type: "application/pdf",
    original_filename: "scan.pdf",
    extraction_metadata: metadata,
  };
  assert.equal(versionIsPdf(version), true);
  assert.equal(versionIsImage(version), false);
  assert.equal(versionUsesOcr(version), true);
  assert.equal(versionExtractorLabel(version), "OCR · DeepSeek Vision");
  assert.equal(extractionMedia({ ...metadata, media: null }), null);
  assert.equal(extractionOcr({ ...metadata, ocr: null }), null);

  const image = {
    mime_type: "image/png",
    original_filename: "foto.png",
    extraction_metadata: {
      ...metadata,
      extractor: "png-v1" as const,
      media: {
        ...metadata.media,
        kind: "image" as const,
        format: "png" as const,
      },
    },
  };
  assert.equal(versionIsImage(image), true);
  assert.equal(versionIsPdf(image), false);
});

test("NeuralWatt OCR metadata/labels follow approved provider contract", () => {
  const neuralMetadata = {
    extractor: "pdf-v1" as const,
    extractor_version: "1",
    content_sha256: "a".repeat(64),
    extraction_char_count: 10,
    extraction_byte_count: 10,
    warnings: [],
    manual_edited_by: null,
    manual_edited_at: null,
    latest_extraction_transition_reason: null,
    discarded_manual_edit: false,
    media: {
      kind: "pdf" as const,
      format: "pdf" as const,
      page_count: 3,
      width: null,
      height: null,
      embedded_text_pages: 1,
      ocr_pages: 2,
      ocr_empty_pages: 0,
    },
    ocr: {
      provider: "neuralwatt" as const,
      purpose: "text_recognition" as const,
      attempts: 3,
      succeeded_pages: 2,
      input_tokens: 1800,
      cached_input_tokens: 200,
      output_tokens: 180,
      model: "deepseek-v4.1-flash-flex" as const,
      service_tier: "flex-35" as const,
      estimated_cost_usd: 0.000228,
    },
  };
  const version = {
    mime_type: "application/pdf",
    original_filename: "scan.pdf",
    extraction_metadata: neuralMetadata,
  };
  assert.equal(extractionOcr(neuralMetadata)?.provider, "neuralwatt");
  assert.equal(versionUsesOcr(version), true);
  assert.equal(versionExtractorLabel(version), "OCR · Neuralwatt (DeepSeek V4.1 Flash)");
  assert.equal(ocrProviderLabel(extractionOcr(neuralMetadata)), "OCR · Neuralwatt (DeepSeek V4.1 Flash)");
  assert.equal(ocrProviderDisplayName(extractionOcr(neuralMetadata)), "Neuralwatt");
  assert.equal(ocrServiceTierLabel("flex-35"), "Flex 35% (flex-35)");
  assert.equal(ocrServiceTierLabel("flex-10"), "Flex 10% (flex-10)");
  assert.equal(formatOcrTokenCount(1800), "1.800 token");
  assert.equal(formatOcrEnergy(293.08), "293,08 J");
  assert.equal(formatOcrEstimatedCostUsd(0.000228), "US$0,0002");

  const unknown = {
    ...neuralMetadata,
    ocr: { ...neuralMetadata.ocr, provider: "other" as never },
  };
  assert.equal(extractionOcr(unknown), null);
  assert.equal(versionExtractorLabel({ mime_type: "application/pdf", original_filename: "scan.pdf", extraction_metadata: unknown }), "OCR · Penyedia tidak dikenal");
});

test("new OCR failure codes hide retry CTA while upstream failure remains retryable", () => {
  assert.equal(isNonReprocessableFailureCode("OCR_TIER_MISMATCH"), true);
  assert.equal(isNonReprocessableFailureCode("OCR_COST_LIMIT"), true);
  assert.equal(isNonReprocessableFailureCode("OCR_UPSTREAM_UNAVAILABLE"), false);
  assert.equal(isNonReprocessableFailureCode("OCR_TIMEOUT"), false);
  assert.equal(isNonReprocessableFailureCode(null), false);
});
