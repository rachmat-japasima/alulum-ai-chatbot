export class AuthRequestError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status: number, code = "AUTH_FAILED") {
    super(message);
    this.name = "AuthRequestError";
    this.status = status;
    this.code = code;
  }
}

export async function postAuth<T extends Record<string, unknown>>(
  path: string,
  body: Record<string, unknown>,
): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(body),
  });
  const responseBody = (await response.json().catch(() => null)) as
    | (Record<string, unknown> & {
        code?: string;
        message?: string;
        error?: { code?: string; message?: string };
      })
    | null;

  if (!response.ok) {
    throw new AuthRequestError(
      responseBody?.error?.message ?? responseBody?.message ?? "Permintaan gagal.",
      response.status,
      responseBody?.error?.code ?? responseBody?.code,
    );
  }
  return (responseBody ?? {}) as T;
}
