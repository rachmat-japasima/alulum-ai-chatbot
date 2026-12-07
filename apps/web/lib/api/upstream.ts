import {
  ConversationApiError,
  conversationApiError,
} from "./conversations.ts";
import { UPSTREAM_TIMEOUT_MS } from "./timeout.ts";

/**
 * Fetches one Go API resource with a bounded timeout. Any transport failure
 * (including AbortSignal.timeout) becomes the safe unavailable state.
 */
export async function fetchUpstreamJson(
  url: URL,
  token: string,
  timeoutMs = UPSTREAM_TIMEOUT_MS,
): Promise<unknown> {
  let response: Response;
  try {
    response = await fetch(url, {
      headers: {
        accept: "application/json",
        authorization: `Bearer ${token}`,
      },
      cache: "no-store",
      signal: AbortSignal.timeout(timeoutMs),
    });
  } catch {
    throw new ConversationApiError(
      "API aplikasi tidak tersedia.",
      503,
      "API_UNAVAILABLE",
    );
  }

  const body: unknown = await response.json().catch(() => null);
  if (!response.ok) throw conversationApiError(response.status, body);
  return body;
}
