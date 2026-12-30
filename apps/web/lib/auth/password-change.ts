export const PASSWORD_MIN_LENGTH = 12;
export const PASSWORD_MAX_LENGTH = 128;

export type PasswordChangeInput = {
  currentPassword: string;
  newPassword: string;
  confirmation: string;
};

/** Client-side UX validation; Better Auth stays the security boundary. */
export function passwordChangeSuccessMessage(
  revokeOtherSessions: boolean,
): string {
  return revokeOtherSessions
    ? "Kata sandi berhasil diperbarui. Sesi ini tetap aktif; sesi lain telah dikeluarkan."
    : "Kata sandi berhasil diperbarui. Sesi ini dan sesi lain tetap aktif.";
}

export function validatePasswordChange(
  input: PasswordChangeInput,
): string | null {
  if (!input.currentPassword) return "Masukkan kata sandi saat ini.";
  if (input.newPassword.length < PASSWORD_MIN_LENGTH) {
    return `Kata sandi baru minimal ${PASSWORD_MIN_LENGTH} karakter.`;
  }
  if (input.newPassword.length > PASSWORD_MAX_LENGTH) {
    return `Kata sandi baru maksimal ${PASSWORD_MAX_LENGTH} karakter.`;
  }
  if (input.newPassword === input.currentPassword) {
    return "Kata sandi baru harus berbeda dari kata sandi saat ini.";
  }
  if (input.newPassword !== input.confirmation) {
    return "Konfirmasi kata sandi baru tidak cocok.";
  }
  return null;
}
