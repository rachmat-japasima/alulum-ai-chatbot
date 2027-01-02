"use client";

import type * as React from "react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { CheckCircle2, LoaderCircle, Upload } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import { ApiError } from "../../lib/api/client.ts";
import { toast } from "@/lib/ui/toast";
import {
  canRetryUpload,
  classifyUploadFailure,
  getIntakePolicy,
  getVersion,
  initialUploadRecovery,
  KNOWLEDGE_VERSION_NOTES_MAX,
  knowledgeUploadFingerprint,
  lookupIntake,
  retryDisabledReason,
  uploadAnnouncementBucket,
  uploadDocument,
  uploadRecoveryNext,
  uploadVersion,
  type CreateKnowledgeIntakeResult,
  type KnowledgeUnit,
  type UploadProgress,
  type UploadRecoveryState,
} from "../../lib/api/knowledge.ts";
import {
  acceptForFormats,
  codePointLength,
  fileFormatFromName,
  fileSizeLabel,
  formatBytes,
  isImageFileFormat,
  knowledgeErrorCopy,
  knownFailureCopy,
  supportedFormatsDescription,
  uploadFormatHelper,
  uploadTimeoutSeconds,
  validateUploadFile,
  versionFileMeta,
} from "./format.ts";
import {
  FailureRecovery,
  FileSummary,
  FormatChips,
  METADATA_MEDIA_NOTE,
  ProcessingState,
  probeImageFile,
  revokeUrl,
  type ImageDimensions,
  type ProcessingPhase,
} from "./media-ui.tsx";
import {
  FALLBACK_POLICY,
  normalizeIntakePolicy,
  type ResolvedKnowledgeIntakePolicy,
} from "./media-types.ts";
import {
  AlertBox,
  ErrorPanel,
  LoadingPanel,
  StatusBadge,
  useAsync,
} from "./ui.tsx";

type Step =
  | "file"
  | "metadata"
  | "uploading"
  | "checking"
  | "processing"
  | "failed"
  | "success";

type ProcessingInfo = {
  documentId: string;
  versionId: string;
  phase: ProcessingPhase;
};

type LogicalUpload = {
  key: string;
  operation: "create_document" | "create_version";
  documentId?: string;
  fingerprint: string;
};

type MetadataFields = {
  title: string;
  educationUnitId: string;
  category: string;
  academicYear: string;
  language: string;
  validFrom: string;
  validUntil: string;
  versionNotes: string;
};

export function UploadFlow({
  units,
  documentId,
}: {
  units: KnowledgeUnit[];
  documentId?: string;
}) {
  const router = useRouter();
  const versionMode = Boolean(documentId);
  const { state: policyState } = useAsync("intake-policy", getIntakePolicy);
  const policy: ResolvedKnowledgeIntakePolicy =
    policyState.status === "ready"
      ? normalizeIntakePolicy(policyState.data) ?? FALLBACK_POLICY
      : FALLBACK_POLICY;
  const maxAttempts = policy.max_upload_attempts || 3;

  const [step, setStep] = useState<Step>("file");
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState<string | null>(null);
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const [imageDimensions, setImageDimensions] =
    useState<ImageDimensions | null>(null);
  const [validatingImage, setValidatingImage] = useState(false);
  const [failedError, setFailedError] = useState<unknown>(null);
  const [failedCode, setFailedCode] = useState<string | null>(null);
  const [processing, setProcessing] = useState<ProcessingInfo | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const fileErrorRef = useRef<HTMLDivElement>(null);
  const previewUrlRef = useRef<string | null>(null);
  const acceptGenerationRef = useRef(0);
  const processingGenerationRef = useRef(0);
  const processingTimerRef = useRef<number | null>(null);
  const [fields, setFields] = useState<MetadataFields>({
    title: "",
    educationUnitId: units[0]?.id ?? "",
    category: "",
    academicYear: "",
    language: "id",
    validFrom: "",
    validUntil: "",
    versionNotes: "",
  });
  const [formError, setFormError] = useState<string | null>(null);
  const [recovery, setRecovery] = useState<UploadRecoveryState>(
    initialUploadRecovery(maxAttempts),
  );
  const recoveryRef = useRef(recovery);
  const [logicalKey, setLogicalKey] = useState<string | null>(null);
  const logicalUploadRef = useRef<LogicalUpload | null>(null);
  const pollTimerRef = useRef<number | null>(null);
  const successHeadingRef = useRef<HTMLHeadingElement>(null);
  const uploadAbortRef = useRef<AbortController | null>(null);
  const lookupAbortRef = useRef<AbortController | null>(null);
  const lookupGenerationRef = useRef(0);
  const announcedBucketRef = useRef(-1);

  const [uploadProgress, setUploadProgress] = useState<UploadProgress | null>(
    null,
  );
  const [announcement, setAnnouncement] = useState("Mengunggah berkas…");
  const [lookupBusy, setLookupBusy] = useState(false);
  const [lookupError, setLookupError] = useState<string | null>(null);
  const [result, setResult] = useState<CreateKnowledgeIntakeResult | null>(null);
  const [replayed, setReplayed] = useState(false);

  const timeoutSeconds = uploadTimeoutSeconds(policy);
  const selectedFormat = file ? fileFormatFromName(file.name) : "";
  const isMediaSelection =
    isImageFileFormat(selectedFormat) || selectedFormat === "pdf";

  useEffect(() => {
    recoveryRef.current = recovery;
  }, [recovery]);

  useEffect(() => {
    if (step !== "success") return;
    successHeadingRef.current?.focus();
  }, [step]);

  useEffect(() => {
    if (fileError) fileErrorRef.current?.focus();
  }, [fileError]);

  function setPreviewFileUrl(url: string | null) {
    revokeUrl(previewUrlRef.current);
    previewUrlRef.current = url;
    setPreviewUrl(url);
  }

  function stopProcessing() {
    processingGenerationRef.current += 1;
    if (processingTimerRef.current !== null) {
      window.clearTimeout(processingTimerRef.current);
      processingTimerRef.current = null;
    }
  }

  function beginProcessing(
    documentIdForVersion: string,
    versionId: string,
    format: string,
  ) {
    stopProcessing();
    const generation = processingGenerationRef.current;
    const phase: ProcessingPhase =
      format === "pdf"
        ? "extracting-pdf"
        : isImageFileFormat(format)
          ? "extracting-image"
          : "checking";
    setProcessing({
      documentId: documentIdForVersion,
      versionId,
      phase,
    });
    setStep("processing");

    const poll = async () => {
      if (processingGenerationRef.current !== generation) return;
      try {
        const version = await getVersion(documentIdForVersion, versionId);
        if (processingGenerationRef.current !== generation) return;
        if (version.status === "processing") {
          processingTimerRef.current = window.setTimeout(() => {
            void poll();
          }, 2000);
          return;
        }
        setProcessing(null);
        if (version.status === "failed") {
          setFailedError(null);
          setFailedCode(version.failure_code);
          setStep("failed");
          return;
        }
        setResult((current) =>
          current ? { ...current, version: { ...current.version, ...version } } : current,
        );
        setStep("success");
      } catch {
        if (processingGenerationRef.current !== generation) return;
        processingTimerRef.current = window.setTimeout(() => {
          void poll();
        }, 3000);
      }
    };
    processingTimerRef.current = window.setTimeout(() => {
      void poll();
    }, 1200);
  }

  /**
   * Stops every consequence of the current lookup: the request, its scheduled
   * retry, and any late response that would otherwise write state for the
   * upload that replaced it.
   */
  function invalidateLookup() {
    lookupGenerationRef.current += 1;
    lookupAbortRef.current?.abort();
    lookupAbortRef.current = null;
    if (pollTimerRef.current !== null) {
      window.clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
  }

  useEffect(() => {
    return () => {
      lookupGenerationRef.current += 1;
      lookupAbortRef.current?.abort();
      uploadAbortRef.current?.abort();
      processingGenerationRef.current += 1;
      if (processingTimerRef.current !== null) {
        window.clearTimeout(processingTimerRef.current);
        processingTimerRef.current = null;
      }
      if (pollTimerRef.current !== null) {
        window.clearTimeout(pollTimerRef.current);
        pollTimerRef.current = null;
      }
      revokeUrl(previewUrlRef.current);
      previewUrlRef.current = null;
    };
  }, []);

  function scheduleLookup(delay = 2500) {
    if (pollTimerRef.current !== null) {
      window.clearTimeout(pollTimerRef.current);
    }
    pollTimerRef.current = window.setTimeout(() => {
      pollTimerRef.current = null;
      void checkQueue();
    }, delay);
  }

  function acceptFile(candidate: File | null) {
    if (!candidate) return;
    const generation = acceptGenerationRef.current + 1;
    acceptGenerationRef.current = generation;
    setFileError(null);
    const error = validateUploadFile(candidate, policy);
    if (error) {
      setFileError(error);
      setFile(null);
      setValidatingImage(false);
      setImageDimensions(null);
      setPreviewFileUrl(null);
      return;
    }
    const format = fileFormatFromName(candidate.name);
    setFormError(null);
    if (!isImageFileFormat(format)) {
      setValidatingImage(false);
      setImageDimensions(null);
      setPreviewFileUrl(null);
      setFile(candidate);
      setStep("metadata");
      return;
    }
    setFile(candidate);
    setImageDimensions(null);
    setPreviewFileUrl(null);
    setValidatingImage(true);
    void probeImageFile(candidate, policy).then((probed) => {
      if (acceptGenerationRef.current !== generation) {
        if (probed.ok && probed.previewUrl) revokeUrl(probed.previewUrl);
        return;
      }
      setValidatingImage(false);
      if (!probed.ok) {
        setFile(null);
        setImageDimensions(null);
        setPreviewFileUrl(null);
        setFileError(probed.error);
        return;
      }
      if (probed.previewUrl && probed.width !== null && probed.height !== null) {
        setPreviewFileUrl(probed.previewUrl);
        setImageDimensions({ width: probed.width, height: probed.height });
      }
      setStep("metadata");
    });
  }

  function onDrop(event: React.DragEvent<HTMLDivElement>) {
    event.preventDefault();
    setDragActive(false);
    acceptFile(event.dataTransfer.files?.[0] ?? null);
  }

  function validateMetadata(): string | null {
    if (!versionMode) {
      if (!fields.title.trim()) return "Judul dokumen wajib diisi.";
      if (!fields.educationUnitId) return "Unit pendidikan wajib dipilih.";
      if (!fields.category.trim()) return "Kategori wajib diisi.";
    }
    if (!fields.academicYear.trim()) return "Tahun ajaran wajib diisi.";
    if (!fields.language.trim()) return "Bahasa wajib diisi.";
    if (!fields.validFrom) return "Berlaku mulai wajib diisi.";
    if (fields.validUntil && fields.validUntil < fields.validFrom) {
      return "Tanggal tidak valid. Berlaku sampai harus pada atau setelah berlaku mulai.";
    }
    if (codePointLength(fields.versionNotes) > KNOWLEDGE_VERSION_NOTES_MAX) {
      return `Catatan versi maksimal ${KNOWLEDGE_VERSION_NOTES_MAX} karakter.`;
    }
    return null;
  }

  function reportUploadProgress(next: UploadProgress) {
    setUploadProgress(next);
    const bucket = uploadAnnouncementBucket(next);
    if (bucket === null) {
      if (announcedBucketRef.current !== -2) {
        announcedBucketRef.current = -2;
        setAnnouncement(
          "Mengunggah berkas. Ukuran total belum tersedia.",
        );
      }
      return;
    }
    if (bucket === announcedBucketRef.current) return;
    announcedBucketRef.current = bucket;
    setAnnouncement(
      bucket >= 100
        ? "Unggahan 100 persen. Menunggu konfirmasi server."
        : `Mengunggah ${bucket} persen. ${formatBytes(
            next.loaded,
          )} dari ${formatBytes(next.total ?? 0)}.`,
    );
  }

  function cancelUpload() {
    uploadAbortRef.current?.abort();
    toast.info("Unggahan dibatalkan.");
  }

  function uploadFingerprint(selected: File): string {
    return knowledgeUploadFingerprint({
      operation: versionMode ? "create_version" : "create_document",
      documentId,
      file: selected,
      title: fields.title,
      educationUnitId: fields.educationUnitId,
      category: fields.category,
      language: fields.language,
      academicYear: fields.academicYear,
      validFrom: fields.validFrom,
      validUntil: fields.validUntil,
      versionNotes: fields.versionNotes,
    });
  }

  async function startUpload(retry: boolean) {
    if (!file) return;
    const fingerprint = uploadFingerprint(file);
    if (
      logicalUploadRef.current &&
      logicalUploadRef.current.fingerprint !== fingerprint
    ) {
      invalidateLookup();
      logicalUploadRef.current = null;
      setLogicalKey(null);
      const reset = initialUploadRecovery(maxAttempts);
      recoveryRef.current = reset;
      setRecovery(reset);
      setLookupError(null);
      setLookupBusy(false);
    }
    const current = recoveryRef.current;
    if (retry && !canRetryUpload(current)) return;
    const next = uploadRecoveryNext(current, { type: "start" });
    if (next.phase !== "uploading") {
      // An unchanged source keeps its key; resubmitting resumes the lookup
      // instead of posting a duplicate.
      if (
        recoveryRef.current.phase === "checking" &&
        logicalUploadRef.current?.fingerprint === fingerprint
      ) {
        setStep("checking");
        void checkQueue();
      }
      return;
    }

    if (!logicalUploadRef.current) {
      const key = globalThis.crypto.randomUUID();
      logicalUploadRef.current = {
        key,
        operation: versionMode ? "create_version" : "create_document",
        documentId,
        fingerprint,
      };
      setLogicalKey(key);
    }
    const logical = logicalUploadRef.current;

    const controller = new AbortController();
    uploadAbortRef.current = controller;
    announcedBucketRef.current = -1;
    setUploadProgress(null);
    setAnnouncement("Mengunggah berkas…");
    setRecovery(next);
    recoveryRef.current = next;
    setLookupError(null);
    setLookupBusy(false);
    setStep("uploading");

    try {
      const options = {
        idempotencyKey: logical.key,
        attempt: next.attempt,
        signal: controller.signal,
        timeoutMs: policy.body_read_timeout_ms,
        onProgress: reportUploadProgress,
      };
      const uploaded =
        logical.operation === "create_version" && logical.documentId
          ? await uploadVersion(
              logical.documentId,
              {
                file,
                language: fields.language,
                academicYear: fields.academicYear.trim(),
                validFrom: fields.validFrom,
                validUntil: fields.validUntil || undefined,
                versionNotes: fields.versionNotes.trim() || undefined,
              },
              options,
            )
          : await uploadDocument(
              {
                file,
                title: fields.title.trim(),
                educationUnitId: fields.educationUnitId,
                category: fields.category.trim(),
                language: fields.language,
                academicYear: fields.academicYear.trim(),
                validFrom: fields.validFrom,
                validUntil: fields.validUntil || undefined,
                versionNotes: fields.versionNotes.trim() || undefined,
              },
              options,
            );
      setUploadProgress({
        loaded: file.size,
        total: file.size,
        lengthComputable: true,
        percent: 100,
      });
      setResult(uploaded.result);
      setReplayed(uploaded.replayed);
      setRecovery((value) =>
        uploadRecoveryNext(value, { type: "lookup_completed" }),
      );
      if (uploaded.result.version.status === "processing") {
        beginProcessing(
          uploaded.result.document.id,
          uploaded.result.version.id,
          fileFormatFromName(file.name),
        );
      } else {
        setStep("success");
      }
      toast.success("Berkas berhasil diunggah dan sedang diproses.");
    } catch (error) {
      const failure = classifyUploadFailure(error);
      if (failure.kind === "fatal") {
        const message = knowledgeErrorCopy(failure.error);
        setFailedError(failure.error);
        setFailedCode(
          failure.error instanceof ApiError ? failure.error.code : null,
        );
        toast.error(message);
        setStep("failed");
        logicalUploadRef.current = null;
        setLogicalKey(null);
        setRecovery(initialUploadRecovery(maxAttempts));
        return;
      }
      if (failure.kind === "exhausted") {
        setRecovery((value) => ({ ...value, phase: "exhausted" }));
        setStep("checking");
        return;
      }
      setRecovery((value) => uploadRecoveryNext(value, { type: "ambiguous" }));
      setStep("checking");
      void checkQueue();
    } finally {
      if (uploadAbortRef.current === controller) {
        uploadAbortRef.current = null;
      }
    }
  }

  /**
   * Server-authoritative queue lookup. Retry stays disabled unless the lookup
   * completes with found=false and attempts remain.
   */
  async function checkQueue() {
    const logical = logicalUploadRef.current;
    if (!logical) return;
    const generation = lookupGenerationRef.current;
    const key = logical.key;
    lookupAbortRef.current?.abort();
    const controller = new AbortController();
    lookupAbortRef.current = controller;
    // A response is applied only while it still belongs to the active logical
    // upload and generation; replacement, reset, or unmount makes it stale.
    const isCurrent = () =>
      lookupGenerationRef.current === generation &&
      logicalUploadRef.current?.key === key &&
      !controller.signal.aborted;
    setLookupBusy(true);
    setLookupError(null);
    try {
      const lookup = await lookupIntake(
        logical.key,
        logical.operation,
        logical.documentId,
        controller.signal,
      );
      if (!isCurrent()) return;
      if (lookup.found && lookup.state === "completed" && lookup.result) {
        setResult(lookup.result);
        setRecovery((value) => {
          const next = uploadRecoveryNext(value, { type: "lookup_completed" });
          recoveryRef.current = next;
          return next;
        });
        setStep("success");
        toast.success("Pemrosesan unggahan selesai.");
        return;
      }
      if (lookup.found && lookup.state === "in_progress") {
        setRecovery((value) => {
          const next = uploadRecoveryNext(value, { type: "lookup_in_progress" });
          recoveryRef.current = next;
          return next;
        });
        scheduleLookup();
        return;
      }
      setRecovery((value) => {
        const next = uploadRecoveryNext(value, { type: "lookup_not_found" });
        recoveryRef.current = next;
        return next;
      });
    } catch (error) {
      if (!isCurrent()) return;
      setRecovery((value) => {
        const next = uploadRecoveryNext(value, { type: "lookup_error" });
        recoveryRef.current = next;
        return next;
      });
      const message = knowledgeErrorCopy(error);
      setLookupError(message);
      toast.error(message);
    } finally {
      if (lookupAbortRef.current === controller) {
        lookupAbortRef.current = null;
        if (isCurrent()) setLookupBusy(false);
      }
    }
  }

  function resetForNewLogicalUpload() {
    invalidateLookup();
    stopProcessing();
    acceptGenerationRef.current += 1;
    logicalUploadRef.current = null;
    setLogicalKey(null);
    setRecovery(initialUploadRecovery(maxAttempts));
    setResult(null);
    setReplayed(false);
    setLookupBusy(false);
    setLookupError(null);
    setFile(null);
    setFileError(null);
    setPreviewFileUrl(null);
    setImageDimensions(null);
    setValidatingImage(false);
    setFailedError(null);
    setFailedCode(null);
    setProcessing(null);
    setStep("file");
  }

  if (policyState.status === "loading") {
    return <LoadingPanel label="Memuat kebijakan unggahan…" />;
  }

  if (policyState.status === "error") {
    return (
      <ErrorPanel
        title="Kebijakan unggahan tidak dapat dimuat"
        message={knowledgeErrorCopy(policyState.error)}
        onRetry={() => router.refresh()}
        backHref="/knowledge"
      />
    );
  }

  return (
    <div className="space-y-6 pb-24 sm:pb-0">
      <PageHeader
        title={versionMode ? "Unggah versi baru" : "Unggah dokumen"}
        description={
          versionMode
            ? "Berkas sumber baru menjadi versi kerja. Konten yang sudah dipublikasikan tetap aktif sampai publikasi baru dikonfirmasi."
            : supportedFormatsDescription(policy.supported_formats)
        }
        actions={
          <Link
            href="/knowledge"
            className={cn(
              buttonVariants({ variant: "outline" }),
              "h-11 min-w-11",
            )}
          >
            Kembali ke daftar
          </Link>
        }
      />

      <ol
        className="flex flex-wrap items-center gap-3 text-sm"
        aria-label="Langkah unggahan"
      >
        {[
          { id: "file", label: "Berkas" },
          { id: "metadata", label: "Metadata" },
          { id: "uploading", label: "Unggah" },
        ].map((item, index) => {
          const order = [
            "file",
            "metadata",
            "uploading",
            "checking",
            "processing",
            "failed",
            "success",
          ];
          const current = order.indexOf(
            step === "checking" ||
              step === "processing" ||
              step === "failed" ||
              step === "success"
              ? "uploading"
              : step,
          );
          const active = index === current;
          const done = index < current;
          return (
            <li
              key={item.id}
              className={cn(
                "inline-flex items-center gap-2 rounded-full border px-3 py-1.5",
                active
                  ? "border-primary bg-primary text-primary-foreground"
                  : done
                    ? "bg-card"
                    : "bg-card text-muted-foreground",
              )}
              aria-current={active ? "step" : undefined}
            >
              <span
                className={cn(
                  "flex size-5 items-center justify-center rounded-full text-[11px] font-semibold",
                  active ? "bg-primary-foreground/20" : "bg-muted",
                )}
              >
                {done ? (
                  <CheckCircle2 className="size-3.5" aria-hidden />
                ) : (
                  index + 1
                )}
              </span>
              {item.label}
            </li>
          );
        })}
      </ol>

      {step === "file" ? (
        <Card>
          <CardHeader>
            <CardTitle>Pilih berkas sumber</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div
              onDragOver={(event) => {
                event.preventDefault();
                setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={onDrop}
              className={cn(
                "flex flex-col items-center justify-center gap-3 rounded-xl border-2 border-dashed px-6 py-10 text-center",
                dragActive
                  ? "border-primary bg-primary/5"
                  : "border-border bg-muted/20",
              )}
            >
              <Upload className="size-8 text-muted-foreground" aria-hidden />
              <p className="text-base font-semibold">
                Tarik berkas ke sini atau pilih dari komputer
              </p>
              <p
                id="knowledge-upload-format-help"
                className="text-sm text-muted-foreground"
              >
                {uploadFormatHelper(policy)}
              </p>
              <label
                className={cn(
                  buttonVariants({ variant: "default" }),
                  "h-11 min-w-11 cursor-pointer",
                )}
              >
                Pilih berkas
                <input
                  type="file"
                  className="sr-only"
                  aria-label="Pilih berkas sumber"
                  aria-describedby="knowledge-upload-format-help"
                  accept={acceptForFormats(policy.supported_formats)}
                  onChange={(event) => {
                    acceptFile(event.target.files?.[0] ?? null);
                    event.target.value = "";
                  }}
                />
              </label>
              <FormatChips
                formats={policy.supported_formats}
                maxFileBytes={policy.max_file_bytes}
              />
            </div>

            {fileError ? (
              <div ref={fileErrorRef} tabIndex={-1} className="outline-none">
                <AlertBox tone="danger" title="Berkas belum dapat dipakai">
                  {fileError}
                </AlertBox>
              </div>
            ) : null}

            {file ? (
              <FileSummary
                file={file}
                previewUrl={previewUrl}
                dimensions={imageDimensions}
                validating={validatingImage}
                onRemove={() => {
                  acceptGenerationRef.current += 1;
                  setValidatingImage(false);
                  setFile(null);
                  setPreviewFileUrl(null);
                  setImageDimensions(null);
                  setStep("file");
                }}
              />
            ) : null}

            <p className="text-xs text-muted-foreground">
              Satu berkas per unggahan. Berkas yang ditolak tidak dikirim ke
              penyimpanan.
            </p>
          </CardContent>
        </Card>
      ) : null}

      {step === "metadata" ? (
        <form
          onSubmit={(event: FormEvent<HTMLFormElement>) => {
            event.preventDefault();
            const error = validateMetadata();
            if (error) {
              setFormError(error);
              return;
            }
            setFormError(null);
            void startUpload(false);
          }}
          className="space-y-4"
        >
          <Card>
            <CardHeader>
              <CardTitle>Metadata dokumen</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-4 sm:grid-cols-2">
              {file ? (
                <FileSummary
                  className="sm:col-span-2"
                  file={file}
                  previewUrl={previewUrl}
                  dimensions={imageDimensions}
                  validating={validatingImage}
                  onRemove={() => setStep("file")}
                />
              ) : null}
              {versionMode && isMediaSelection ? (
                <p className="text-xs text-muted-foreground sm:col-span-2">
                  {METADATA_MEDIA_NOTE}
                </p>
              ) : null}

              {!versionMode ? (
                <>
                  <Field
                    label="Judul dokumen"
                    required
                    htmlFor="knowledge-title"
                  >
                    <Input
                      id="knowledge-title"
                      value={fields.title}
                      onChange={(event) =>
                        setFields((value) => ({
                          ...value,
                          title: event.target.value,
                        }))
                      }
                      maxLength={300}
                      className="h-11"
                      required
                    />
                  </Field>
                  {isMediaSelection ? (
                    <p className="text-xs text-muted-foreground sm:col-span-2">
                      {METADATA_MEDIA_NOTE}
                    </p>
                  ) : null}
                  <Field
                    label="Unit pendidikan"
                    required
                    htmlFor="knowledge-upload-unit"
                  >
                    <select
                      id="knowledge-upload-unit"
                      value={fields.educationUnitId}
                      onChange={(event) =>
                        setFields((value) => ({
                          ...value,
                          educationUnitId: event.target.value,
                        }))
                      }
                      className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm"
                      required
                    >
                      {units.length === 0 ? (
                        <option value="">Belum ada unit aktif</option>
                      ) : (
                        units.map((unit) => (
                          <option key={unit.id} value={unit.id}>
                            {unit.name}
                          </option>
                        ))
                      )}
                    </select>
                  </Field>
                  <Field
                    label="Kategori"
                    required
                    htmlFor="knowledge-category-input"
                  >
                    <Input
                      id="knowledge-category-input"
                      value={fields.category}
                      onChange={(event) =>
                        setFields((value) => ({
                          ...value,
                          category: event.target.value,
                        }))
                      }
                      maxLength={100}
                      className="h-11"
                      required
                    />
                  </Field>
                </>
              ) : null}

              <Field
                label="Tahun ajaran"
                required
                htmlFor="knowledge-academic-year"
              >
                <Input
                  id="knowledge-academic-year"
                  value={fields.academicYear}
                  onChange={(event) =>
                    setFields((value) => ({
                      ...value,
                      academicYear: event.target.value,
                    }))
                  }
                  placeholder="2027/2028"
                  maxLength={16}
                  className="h-11"
                  required
                />
              </Field>
              <Field label="Bahasa" required htmlFor="knowledge-language">
                <Input
                  id="knowledge-language"
                  value={fields.language}
                  onChange={(event) =>
                    setFields((value) => ({
                      ...value,
                      language: event.target.value,
                    }))
                  }
                  maxLength={16}
                  className="h-11"
                  required
                />
              </Field>
              <Field
                label="Berlaku mulai"
                required
                htmlFor="knowledge-valid-from"
              >
                <Input
                  id="knowledge-valid-from"
                  type="date"
                  value={fields.validFrom}
                  onChange={(event) =>
                    setFields((value) => ({
                      ...value,
                      validFrom: event.target.value,
                    }))
                  }
                  className="h-11"
                  required
                />
              </Field>
              <Field label="Berlaku sampai" htmlFor="knowledge-valid-until">
                <Input
                  id="knowledge-valid-until"
                  type="date"
                  value={fields.validUntil}
                  onChange={(event) =>
                    setFields((value) => ({
                      ...value,
                      validUntil: event.target.value,
                    }))
                  }
                  className="h-11"
                />
              </Field>
              <div className="space-y-1.5 sm:col-span-2">
                <label
                  htmlFor="knowledge-version-notes"
                  className="text-sm font-medium"
                >
                  Catatan versi
                </label>
                <Textarea
                  id="knowledge-version-notes"
                  value={fields.versionNotes}
                  onChange={(event) =>
                    setFields((value) => ({
                      ...value,
                      versionNotes: event.target.value,
                    }))
                  }
                  rows={3}
                  aria-describedby="knowledge-version-notes-help"
                  placeholder="Opsional. Catatan internal untuk reviewer."
                />
                <p
                  id="knowledge-version-notes-help"
                  className="text-xs text-muted-foreground"
                >
                  {codePointLength(fields.versionNotes)} /{" "}
                  {KNOWLEDGE_VERSION_NOTES_MAX} karakter. Opsional; tidak dipakai
                  untuk jawaban AI.
                </p>
              </div>

              <div className="sm:col-span-2">
                <AlertBox tone="info" title="Status awal Diproses">
                  Dokumen belum dipakai retrieval. Tinjauan dan publikasi adalah
                  langkah terpisah.
                </AlertBox>
              </div>

              {formError ? (
                <div className="sm:col-span-2">
                  <AlertBox tone="danger">{formError}</AlertBox>
                </div>
              ) : null}
            </CardContent>
          </Card>

          <div className="sticky bottom-0 flex flex-wrap items-center justify-end gap-2 border-t bg-background/95 px-1 py-3 backdrop-blur">
            <Button
              variant="ghost"
              className="h-11 min-w-11"
              onClick={() => setStep("file")}
            >
              Batal
            </Button>
            <Button type="submit" className="h-11 min-w-11">
              Unggah dan proses
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">
            Dengan mengunggah, Anda menyatakan berhak memakai berkas ini.
          </p>
        </form>
      ) : null}

      {step === "uploading" ? (
        <Card>
          <CardHeader>
            <CardTitle>Mengunggah berkas</CardTitle>
          </CardHeader>
          <CardContent className="space-y-5">
            {file ? (
              <div className="text-sm">
                <p className="font-medium">{file.name}</p>
                <p className="text-xs text-muted-foreground">
                  {fileSizeLabel(file)}
                </p>
              </div>
            ) : null}
            <UploadProgressMeter progress={uploadProgress} />
            <p
              className="text-sm text-muted-foreground"
              role="status"
              aria-live="polite"
            >
              {announcement}
            </p>
            <p className="text-xs text-muted-foreground">
              Jangan tutup halaman ini. Batas waktu {timeoutSeconds} detik.
            </p>
            <ol className="space-y-2 text-sm">
              <li className="flex items-center justify-between gap-3">
                <span>Memindai tipe dan ukuran</span>
                <span className="text-xs text-muted-foreground">Selesai</span>
              </li>
              <li className="flex items-center justify-between gap-3 font-medium">
                <span>Mengunggah berkas</span>
                <span className="inline-flex items-center gap-1 text-xs text-primary">
                  <LoaderCircle
                    className="size-3.5 animate-spin motion-reduce:animate-none"
                    aria-hidden
                  />
                  Berjalan
                </span>
              </li>
              <li className="flex items-center justify-between gap-3 text-muted-foreground">
                <span>Menyiapkan antrean pemrosesan</span>
                <span className="text-xs">Menunggu</span>
              </li>
            </ol>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                className="h-11 min-w-11"
                onClick={cancelUpload}
              >
                Batalkan unggahan
              </Button>
            </div>
            <p className="text-xs text-muted-foreground">
              Jika koneksi terputus, periksa antrean sebelum mencoba lagi.
            </p>
          </CardContent>
        </Card>
      ) : null}

      {step === "checking" ? (
        <Card>
          <CardHeader>
            <CardTitle>Unggahan tidak selesai</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <AlertBox tone="warning" title="Cegah unggahan ganda">
              Periksa antrean terlebih dahulu. Jika job{" "}
              {logicalKey ? logicalKey.slice(0, 8) : "unggahan"} sudah
              ada, gunakan job itu. Coba lagi hanya bila tidak ditemukan.
            </AlertBox>
            <p className="text-sm text-muted-foreground" role="status">
              Koneksi terputus setelah {timeoutSeconds} detik. Hasil di server
              belum pasti.
            </p>
            <dl className="grid grid-cols-1 gap-3 rounded-lg border p-4 text-sm sm:grid-cols-3">
              <div>
                <dt className="text-xs text-muted-foreground">Percobaan</dt>
                <dd className="font-medium">
                  {recovery.attempt} dari {recovery.maxAttempts}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Batas waktu</dt>
                <dd className="font-medium">{timeoutSeconds} detik</dd>
              </div>
              <div className="min-w-0">
                <dt className="text-xs text-muted-foreground">ID percobaan</dt>
                <dd className="truncate font-mono text-xs">
                  {logicalKey ?? "—"}
                </dd>
              </div>
            </dl>

            {recovery.phase === "retry_ready" ? (
              <AlertBox tone="info" title="Belum ada">
                Queue lookup tidak menemukan unggahan yang cocok. Coba lagi
                dengan idempotency key yang sama.
              </AlertBox>
            ) : null}
            {recovery.phase === "exhausted" ? (
              <AlertBox tone="danger" title="Perlu bantuan administrator">
                Tidak ada unggahan yang dapat dikonfirmasi setelah{" "}
                {recovery.maxAttempts} percobaan. Kirimkan ID percobaan di atas
                kepada administrator. Jangan mengunggah ulang dengan key ini.
              </AlertBox>
            ) : null}
            {lookupError ? (
              <AlertBox tone="danger">{lookupError}</AlertBox>
            ) : null}
            {recovery.phase === "checking" ? (
              <p className="flex items-center gap-2 text-sm text-muted-foreground">
                <LoaderCircle
                  className={cn(
                    "size-4",
                    lookupBusy && "animate-spin motion-reduce:animate-none",
                  )}
                  aria-hidden
                />
                {lookupBusy
                  ? "Memeriksa antrean…"
                  : "Menunggu pemeriksaan antrean."}
              </p>
            ) : null}

            <p className="text-xs text-muted-foreground">
              Retry nonaktif sampai queue lookup membuktikan tidak ada upload
              yang cocok. Gunakan key yang sama.
            </p>

            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                className="h-11 min-w-11"
                onClick={() => void checkQueue()}
                loading={lookupBusy}
                loadingText="Memeriksa..."
              >
                Periksa antrean
              </Button>
              <Button
                className="h-11 min-w-11"
                onClick={() => void startUpload(true)}
                disabled={!canRetryUpload(recovery)}
                title={retryDisabledReason(recovery) ?? undefined}
              >
                Coba lagi
              </Button>
              <Button
                variant="ghost"
                className="h-11 min-w-11"
                onClick={() => {
                  // Leaving the queue check invalidates its pending request so
                  // an old result cannot land on a replacement upload.
                  invalidateLookup();
                  setLookupBusy(false);
                  setLookupError(null);
                  setStep("metadata");
                }}
              >
                Ganti berkas
              </Button>
              {recovery.phase === "exhausted" ? (
                <Button
                  variant="outline"
                  className="h-11 min-w-11"
                  onClick={resetForNewLogicalUpload}
                >
                  Mulai unggahan baru
                </Button>
              ) : null}
              <Link
                href="/knowledge/queue"
                className={cn(
                  buttonVariants({ variant: "ghost" }),
                  "h-11 min-w-11",
                )}
              >
                Buka antrean
              </Link>
            </div>
          </CardContent>
        </Card>
      ) : null}

      {step === "processing" && processing ? (
        <ProcessingState
          phase={processing.phase}
          ocrPageTimeoutSeconds={
            policyState.status === "ready" &&
            Number.isInteger(policy.ocr_page_timeout_ms) &&
            policy.ocr_page_timeout_ms >= 1000
              ? Math.round(policy.ocr_page_timeout_ms / 1000)
              : undefined
          }
        />
      ) : null}

      {step === "failed" ? (
        <Card>
          <CardHeader>
            <CardTitle>Unggah gagal</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {failedError ? (
              <FailureRecovery
                code={failedCode}
                title={knownFailureCopy(failedCode)?.title ?? "Unggah gagal"}
                message={knowledgeErrorCopy(failedError)}
                onReplace={resetForNewLogicalUpload}
              />
            ) : (
              <FailureRecovery
                code={failedCode}
                onReplace={resetForNewLogicalUpload}
              />
            )}
          </CardContent>
        </Card>
      ) : null}

      {step === "success" && result ? (
        <Card>
          <CardContent className="space-y-4 pt-5">
            <h2
              ref={successHeadingRef}
              tabIndex={-1}
              role="status"
              className="text-2xl font-semibold outline-none"
            >
              Unggah selesai
            </h2>
            <AlertBox tone="success" title="Berkas diterima dengan aman">
              Berkas diterima. Versi {result.version.version_number} sedang
              diproses. Anda akan meninjau teksnya sebelum publikasi.
              {replayed
                ? " Permintaan ini adalah pemutaran ulang respons tersimpan."
                : ""}
            </AlertBox>
            <div className="flex flex-wrap items-center gap-2">
              <StatusBadge status={result.document.status} />
              <span className="text-sm text-muted-foreground">
                {versionFileMeta(
                  result.version.original_filename,
                  result.version.mime_type,
                  result.version.size_bytes,
                  result.version.version_number,
                )}
              </span>
            </div>
            <dl className="grid gap-3 rounded-lg border p-4 text-sm sm:grid-cols-3">
              <div>
                <dt className="text-xs text-muted-foreground">Berkas</dt>
                <dd className="break-words font-medium">
                  {result.version.original_filename}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Status</dt>
                <dd className="font-medium">Diproses</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">ID unggahan</dt>
                <dd className="truncate font-mono text-xs">
                  {logicalKey ?? result.document.id}
                </dd>
              </div>
            </dl>
            <p className="text-xs text-muted-foreground">
              Anda dapat menutup halaman ini. Pemrosesan berjalan di server.
            </p>
            <div className="flex flex-wrap gap-2">
              {result.version.status === "pending_review" ? (
                <Link
                  href={`/knowledge/${result.document.id}/versions/${result.version.id}`}
                  className={cn(
                    buttonVariants({ variant: "default" }),
                    "h-11 min-w-11",
                  )}
                >
                  Tinjau versi
                </Link>
              ) : null}
              <Link
                href={`/knowledge/${result.document.id}`}
                className={cn(
                  buttonVariants({
                    variant:
                      result.version.status === "pending_review"
                        ? "outline"
                        : "default",
                  }),
                  "h-11 min-w-11",
                )}
              >
                Lihat dokumen
              </Link>
              <Link
                href="/knowledge/queue"
                className={cn(
                  buttonVariants({ variant: "outline" }),
                  "h-11 min-w-11",
                )}
              >
                Lihat antrean
              </Link>
              <Link
                href="/knowledge"
                className={cn(
                  buttonVariants({ variant: "ghost" }),
                  "h-11 min-w-11",
                )}
              >
                Kembali ke daftar
              </Link>
            </div>
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}

function UploadProgressMeter({
  progress,
}: {
  progress: UploadProgress | null;
}) {
  const known =
    progress !== null &&
    progress.percent !== null &&
    progress.total !== null;
  const percent = progress?.percent ?? null;

  return (
    <div className="space-y-2">
      <div
        role="progressbar"
        aria-label="Progres unggahan berkas"
        aria-valuemin={known ? 0 : undefined}
        aria-valuemax={known ? 100 : undefined}
        aria-valuenow={known ? percent ?? undefined : undefined}
        className="h-2.5 w-full overflow-hidden rounded-full bg-muted"
      >
        {known ? (
          <div
            className="h-full rounded-full bg-primary transition-[width] motion-reduce:transition-none"
            style={{ width: `${percent}%` }}
          />
        ) : (
          <div className="h-full w-1/3 animate-pulse rounded-full bg-primary motion-reduce:animate-none" />
        )}
      </div>
      {known ? (
        <p className="text-right text-xs font-medium text-muted-foreground">
          {formatBytes(progress.loaded)} dari {formatBytes(progress.total ?? 0)}{" "}
          · {percent}%
        </p>
      ) : (
        <p className="text-right text-xs font-medium text-muted-foreground">
          Ukuran total belum tersedia
        </p>
      )}
    </div>
  );
}

function Field({
  label,
  required,
  htmlFor,
  children,
}: {
  label: string;
  required?: boolean;
  htmlFor: string;
  children: React.ReactNode;
}) {
  return (
    <div className="space-y-1.5">
      <label htmlFor={htmlFor} className="text-sm font-medium">
        {label}
        {required ? <span aria-hidden> *</span> : null}
      </label>
      {children}
    </div>
  );
}
