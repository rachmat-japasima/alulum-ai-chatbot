const SECONDS_PER_MINUTE = 60;
const SECONDS_PER_HOUR = 3600;
const SECONDS_PER_DAY = 86400;

export type DeadLetterQueueState = {
  count: number;
  oldestAgeSeconds: number | null;
};

/** Formats the current dead-letter age safely; null/non-finite means unknown,
 *  not "0 seconds", so operators can tell an empty queue from a missing metric. */
export function formatDeadLetterAge(ageSeconds: number | null): string {
  if (ageSeconds === null || !Number.isFinite(ageSeconds) || ageSeconds < 0) {
    return "umur tidak tersedia";
  }
  if (ageSeconds < SECONDS_PER_MINUTE) {
    return `${Math.round(ageSeconds)} dtk`;
  }
  if (ageSeconds < SECONDS_PER_HOUR) {
    return `${Math.floor(ageSeconds / SECONDS_PER_MINUTE)} mnt`;
  }
  if (ageSeconds < SECONDS_PER_DAY) {
    return `${Math.floor(ageSeconds / SECONDS_PER_HOUR)} jam`;
  }
  return `${Math.floor(ageSeconds / SECONDS_PER_DAY)} hari`;
}

/** Summarizes current dead-letter rows, separate from the rolling 24h counter,
 *  because the queue badge turns degraded on current rows regardless of age. */
export function formatCurrentDeadLetter(input: DeadLetterQueueState): string {
  const count = Number.isFinite(input.count) && input.count > 0 ? Math.trunc(input.count) : 0;
  if (count === 0) {
    return "Dead-letter saat ini: 0 · tidak ada";
  }
  const age = formatDeadLetterAge(input.oldestAgeSeconds);
  return age === "umur tidak tersedia"
    ? `Dead-letter saat ini: ${count} · umur tertua tidak tersedia`
    : `Dead-letter saat ini: ${count} · tertua ${age}`;
}
