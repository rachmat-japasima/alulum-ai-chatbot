const SENSITIVE_METADATA_KEY =
  /(password|passcode|token|secret|backup.?code|totp|cookie|authorization|credential|identity.?assertion)/iu;

export function redactAuditMetadata(
  value: unknown,
  depth = 0,
): unknown {
  if (depth > 8) return "[TRUNCATED]";
  if (Array.isArray(value)) {
    return value
      .slice(0, 100)
      .map((entry) => redactAuditMetadata(entry, depth + 1));
  }
  if (!value || typeof value !== "object") return value;
  return Object.fromEntries(
    Object.entries(value as Record<string, unknown>).flatMap(([key, child]) =>
      SENSITIVE_METADATA_KEY.test(key)
        ? []
        : [[key, redactAuditMetadata(child, depth + 1)]],
    ),
  );
}
