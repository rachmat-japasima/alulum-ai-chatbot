export type AccessNotice = {
  userId: string;
  source: string;
  message: string;
};

export function updateAccessNotice(
  current: AccessNotice | null,
  next: {
    userId: string;
    source: string;
    message: string | null;
  },
): AccessNotice | null {
  if (next.message === null) {
    return current !== null &&
      current.userId === next.userId &&
      current.source === next.source
      ? null
      : current;
  }
  return {
    userId: next.userId,
    source: next.source,
    message: next.message,
  };
}

export function accessNoticeFor(
  notice: AccessNotice | null,
  userId: string,
): string | null {
  return notice !== null && notice.userId === userId ? notice.message : null;
}
