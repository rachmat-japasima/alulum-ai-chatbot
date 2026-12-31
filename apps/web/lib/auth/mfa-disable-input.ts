export type MfaDisableMethod = "totp" | "backup_code";

export type MfaDisableInput = {
  current_password: string;
  method: MfaDisableMethod;
  code: string;
};

export class MfaDisableError extends Error {
  readonly code: string;
  readonly status: number;

  constructor(code: string, status: number, message = "MFA disable failed.") {
    super(message);
    this.name = "MfaDisableError";
    this.code = code;
    this.status = status;
  }
}

export function parseMfaDisableInput(body: unknown): MfaDisableInput {
  if (!body || typeof body !== "object" || Array.isArray(body)) {
    throw new MfaDisableError("INVALID_REQUEST", 400, "The request is invalid.");
  }
  const record = body as Record<string, unknown>;
  const currentPassword = record.current_password;
  const method = record.method;
  const code = record.code;
  if (
    typeof currentPassword !== "string" ||
    currentPassword.length === 0 ||
    (method !== "totp" && method !== "backup_code") ||
    typeof code !== "string" ||
    code.trim().length === 0
  ) {
    throw new MfaDisableError("INVALID_REQUEST", 400, "The request is invalid.");
  }
  return {
    current_password: currentPassword,
    method,
    code: code.trim(),
  };
}
