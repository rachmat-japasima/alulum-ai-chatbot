export type ChatErrorKind =
  | "active-execution"
  | "idempotency-reused"
  | "network"
  | "http";

type ChatErrorOptions = {
  kind: ChatErrorKind;
  status?: number;
  code?: string;
  runId?: string;
  runStatus?: string;
  conversationId?: string;
  replayed?: boolean;
  retryable: boolean;
};

export class ChatApiError extends Error {
  readonly kind: ChatErrorKind;
  readonly status?: number;
  readonly code?: string;
  readonly runId?: string;
  readonly runStatus?: string;
  readonly conversationId?: string;
  readonly replayed: boolean;
  readonly retryable: boolean;

  constructor(message: string, options: ChatErrorOptions) {
    super(message);
    this.name = "ChatApiError";
    this.kind = options.kind;
    this.status = options.status;
    this.code = options.code;
    this.runId = options.runId;
    this.runStatus = options.runStatus;
    this.conversationId = options.conversationId;
    this.replayed = options.replayed ?? false;
    this.retryable = options.retryable;
  }
}

export class ActiveExecutionError extends ChatApiError {
  constructor(options: Omit<ChatErrorOptions, "kind" | "retryable">) {
    super(
      "Eksekusi sebelumnya masih berjalan. Status akan dipulihkan dari server.",
      { ...options, kind: "active-execution", retryable: false },
    );
    this.name = "ActiveExecutionError";
  }
}

export class IdempotencyKeyReusedError extends ChatApiError {
  constructor(options: Omit<ChatErrorOptions, "kind" | "retryable">) {
    super(
      "Kunci pengiriman sudah dipakai untuk isi pesan yang berbeda. Muat ulang percakapan lalu kirim pesan baru.",
      { ...options, kind: "idempotency-reused", retryable: false },
    );
    this.name = "IdempotencyKeyReusedError";
  }
}

export class NetworkError extends ChatApiError {
  constructor(message = "Koneksi terputus.") {
    super(message, { kind: "network", retryable: true });
    this.name = "NetworkError";
  }
}

type ApiErrorEnvelope = {
  error?: {
    code?: string;
    message?: string;
    request_id?: string;
    details?: unknown;
  };
};

function detailString(details: unknown, key: string): string | undefined {
  if (!details || typeof details !== "object") return undefined;
  const value = (details as Record<string, unknown>)[key];
  return typeof value === "string" && value.length > 0 ? value : undefined;
}

function messageForCode(code: string | undefined): string {
  switch (code) {
    case "INVALID_IDEMPOTENCY_KEY":
      return "Kunci pengiriman tidak valid. Coba kirim ulang pesan.";
    case "INVALID_RETRY_REFERENCE":
      return "Percobaan ulang tidak valid. Muat ulang percakapan lalu coba lagi.";
    case "UNAUTHENTICATED":
      return "Sesi tidak diotorisasi oleh API. Silakan masuk kembali.";
    case "AUTH_UNAVAILABLE":
    case "INTERNAL_AUTH_UNAVAILABLE":
      return "Autentikasi API belum dikonfigurasi.";
    case "AGENT_RUNTIME_UNAVAILABLE":
      return "Layanan agen belum tersedia. Coba lagi nanti.";
    case "CONVERSATION_NOT_FOUND":
      return "Percakapan tidak ditemukan atau bukan milik Anda.";
    case "FORBIDDEN":
      return "Anda tidak memiliki izin untuk percakapan ini.";
    case "INVALID_REQUEST":
    case "INVALID_ID":
      return "Permintaan pesan tidak valid.";
    case "HANDLING_MODE_CONFLICT":
      return "Mode manusia aktif — pesan tetap tersimpan, tetapi balasan AI tidak dijalankan.";
    case "REPLAY_UNAVAILABLE":
      return "Hasil eksekusi tersimpan belum dapat diputar ulang.";
    default:
      return "Permintaan gagal. Coba lagi.";
  }
}

export async function toChatError(response: Response): Promise<ChatApiError> {
  let envelope: ApiErrorEnvelope | undefined;
  try {
    envelope = (await response.clone().json()) as ApiErrorEnvelope;
  } catch {
    // Non-JSON error response.
  }

  const code = envelope?.error?.code;
  const details = envelope?.error?.details;
  const status = response.status;
  const runId =
    response.headers.get("X-Run-ID") ?? detailString(details, "run_id");
  const runStatus =
    response.headers.get("X-Run-Status") ?? detailString(details, "status");
  const conversationId =
    response.headers.get("X-Conversation-ID") ??
    detailString(details, "conversation_id");
  const replayed =
    response.headers.get("X-Idempotency-Replay") === "true";

  const options = {
    status,
    code,
    runId,
    runStatus,
    conversationId,
    replayed,
  };

  if (status === 409 && code === "ACTIVE_EXECUTION") {
    return new ActiveExecutionError(options);
  }
  if (status === 409 && code === "IDEMPOTENCY_KEY_REUSED") {
    return new IdempotencyKeyReusedError(options);
  }

  const retryable = status === 408 || status === 429 || status >= 500;
  return new ChatApiError(messageForCode(code), {
    ...options,
    kind: "http",
    retryable,
  });
}

export function isRetryableChatError(error: unknown): boolean {
  return error instanceof ChatApiError && error.retryable;
}

/**
 * The backend's stream error text is safe, but map it to Indonesian copy
 * rather than rendering raw server text.
 */
export function mapStreamErrorText(text: string | undefined): string {
  const normalized = (text ?? "").toLowerCase();
  if (normalized.includes("cancel")) {
    return "Permintaan asisten dibatalkan. Kirim ulang sebagai percobaan baru.";
  }
  if (normalized.includes("timed out") || normalized.includes("timeout")) {
    return "Permintaan asisten melewati batas waktu. Kirim ulang sebagai percobaan baru.";
  }
  if (normalized.includes("could not complete")) {
    return "Asisten tidak dapat menyelesaikan permintaan. Kirim ulang sebagai percobaan baru.";
  }
  return "Asisten tidak dapat menyelesaikan permintaan. Kirim ulang sebagai percobaan baru.";
}

export function safeChatErrorMessage(error: unknown): string {
  if (error instanceof ActiveExecutionError) {
    return error.runId
      ? "Eksekusi sebelumnya masih berjalan. Status sedang dipulihkan."
      : "Percakapan sedang diproses. Muat ulang pesan untuk melihat hasilnya.";
  }
  if (error instanceof IdempotencyKeyReusedError) {
    return error.message;
  }
  if (error instanceof NetworkError) {
    return "Koneksi terputus. Coba lagi; pesan yang sama tidak akan dibuat ganda.";
  }
  if (error instanceof ChatApiError) {
    return error.message;
  }
  return "Permintaan gagal. Coba lagi.";
}
