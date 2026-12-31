export type MfaRoleHint = "required" | "optional" | "unknown";

export type MfaDisableMethod = "totp" | "backup_code";

export type MfaDisableField = "current_password" | "method" | "code";

export type MfaDisableErrorFocus =
  | MfaDisableField
  | "form"
  | "login"
  | "role";

export type MfaDisableErrorView = {
  message: string;
  focus: MfaDisableErrorFocus;
  hideForm: boolean;
  refreshState: boolean;
  redirectToLogin: boolean;
};

export type MfaStatusView = {
  label: string;
  badgeVariant: "success" | "warning";
  description: string;
  canDisable: boolean;
  canEnroll: boolean;
};

export const MFA_STATUS_ACTIVE_REQUIRED = "Aktif (Wajib)";
export const MFA_STATUS_ACTIVE = "Aktif";
export const MFA_STATUS_NOT_ENROLLED = "Belum aktif";
export const MFA_DISABLE_ACTION_LABEL = "Nonaktifkan MFA";
export const MFA_OPTIONAL_SKIP_LABEL = "Lewati untuk sekarang";

export const MFA_REQUIRED_COMPLETION_MESSAGE =
  "MFA wajib untuk peran Anda. Selesaikan pendaftaran MFA untuk melanjutkan.";
export const MFA_REQUIRED_BY_ROLE_NOTICE =
  "MFA wajib untuk peran Anda dan tidak dapat dinonaktifkan.";
export const MFA_DISABLE_SUCCESS_MESSAGE =
  "MFA berhasil dinonaktifkan. Semua sesi lain telah dicabut dan email keamanan telah dikirim ke alamat akun Anda. Sesi saat ini tetap aktif.";
export const MFA_DISABLE_CONFIRMATION_NOTE =
  "Menonaktifkan MFA akan menghapus kunci rahasia dan kode pemulihan, mencabut semua sesi lain, dan mengirim email keamanan. Sesi saat ini tetap aktif.";

export function enrollmentCopy(roleHint: MfaRoleHint): string {
  if (roleHint === "required") {
    return "MFA wajib untuk peran Super Admin dan Administrator sebelum dashboard dapat digunakan.";
  }
  if (roleHint === "optional") {
    return "MFA opsional untuk peran staf Anda. Anda dapat mengaktifkannya sekarang atau melewatinya dan mengaktifkannya nanti dari halaman Profil.";
  }
  return "MFA wajib untuk peran Super Admin dan Administrator. Staf terotorisasi dapat mengaktifkan MFA secara opsional.";
}

export function mfaStatusView({
  mfaEnabled,
  mfaRequired,
  canManageOptionalMfa = !mfaRequired,
}: {
  mfaEnabled: boolean;
  mfaRequired: boolean;
  canManageOptionalMfa?: boolean;
}): MfaStatusView {
  if (!mfaEnabled) {
    return {
      label: MFA_STATUS_NOT_ENROLLED,
      badgeVariant: "warning",
      description: mfaRequired
        ? "MFA wajib untuk peran Anda dan belum aktif."
        : "MFA belum aktif. Anda dapat mengaktifkannya untuk melindungi akun ini.",
      canDisable: false,
      canEnroll: true,
    };
  }
  if (mfaRequired || !canManageOptionalMfa) {
    return {
      label: MFA_STATUS_ACTIVE_REQUIRED,
      badgeVariant: "success",
      description:
        "Akun ini dilindungi kode TOTP. MFA wajib untuk peran Super Admin dan Administrator sehingga tidak dapat dinonaktifkan dari profil.",
      canDisable: false,
      canEnroll: false,
    };
  }
  return {
    label: MFA_STATUS_ACTIVE,
    badgeVariant: "success",
    description:
      "Akun ini dilindungi kode TOTP. Kode pemulihan hanya ditampilkan saat pendaftaran dan tidak dapat dilihat ulang di halaman ini.",
    canDisable: true,
    canEnroll: false,
  };
}

export function validateMfaDisableInput(input: {
  current_password: unknown;
  method: unknown;
  code: unknown;
}): { field: MfaDisableField; message: string } | null {
  if (
    typeof input.current_password !== "string" ||
    input.current_password.length === 0
  ) {
    return {
      field: "current_password",
      message: "Kata sandi saat ini wajib diisi.",
    };
  }
  if (input.method !== "totp" && input.method !== "backup_code") {
    return { field: "method", message: "Pilih metode verifikasi MFA." };
  }
  if (typeof input.code !== "string" || input.code.trim().length === 0) {
    return {
      field: "code",
      message:
        input.method === "backup_code"
          ? "Kode pemulihan wajib diisi."
          : "Kode authenticator wajib diisi.",
    };
  }
  return null;
}

export function mfaDisableErrorView(
  code: string | undefined,
): MfaDisableErrorView {
  const view = (
    message: string,
    focus: MfaDisableErrorFocus,
    flags: Partial<
      Pick<
        MfaDisableErrorView,
        "hideForm" | "refreshState" | "redirectToLogin"
      >
    > = {},
  ): MfaDisableErrorView => ({
    message,
    focus,
    hideForm: flags.hideForm ?? false,
    refreshState: flags.refreshState ?? false,
    redirectToLogin: flags.redirectToLogin ?? false,
  });

  switch (code) {
    case "INVALID_REQUEST":
      return view(
        "Permintaan tidak valid. Periksa kembali kata sandi, metode, dan kode.",
        "form",
      );
    case "UNAUTHENTICATED":
      return view(
        "Sesi Anda tidak valid atau sudah berakhir. Silakan masuk kembali.",
        "login",
        { redirectToLogin: true },
      );
    case "CURRENT_PASSWORD_INVALID":
      return view("Kata sandi saat ini tidak valid.", "current_password");
    case "INVALID_MFA_CODE":
      return view("Kode MFA tidak valid atau sudah tidak berlaku.", "code");
    case "ORIGIN_FORBIDDEN":
      return view(
        "Permintaan ditolak karena asal permintaan tidak valid. Muat ulang halaman lalu coba lagi.",
        "form",
      );
    case "MFA_REQUIRED_BY_ROLE":
      return view(MFA_REQUIRED_BY_ROLE_NOTICE, "role", { hideForm: true });
    case "MFA_NOT_ENABLED":
      return view(
        "MFA sudah dalam keadaan nonaktif. Status halaman diperbarui.",
        "form",
        { refreshState: true },
      );
    case "RATE_LIMITED":
      return view(
        "Terlalu banyak percobaan. Tunggu 15 menit sebelum mencoba menonaktifkan MFA lagi.",
        "form",
      );
    case "RATE_LIMIT_UNAVAILABLE":
      return view(
        "Layanan pembatasan percobaan sedang tidak tersedia. MFA tidak diubah; coba lagi nanti.",
        "form",
      );
    case "AUDIT_UNAVAILABLE":
      return view(
        "Layanan audit keamanan sedang tidak tersedia. MFA tidak diubah; coba lagi nanti.",
        "form",
      );
    case "MFA_DISABLE_UNAVAILABLE":
      return view(
        "Layanan penonaktifan MFA sedang tidak tersedia. MFA tidak diubah; coba lagi nanti.",
        "form",
      );
    case "AUTH_OUTCOME_UNKNOWN":
      return view(
        "Hasil penonaktifan MFA tidak diketahui. Muat ulang halaman untuk memeriksa status terbaru.",
        "form",
        { refreshState: true },
      );
    default:
      return view("MFA tidak dapat dinonaktifkan. Coba lagi.", "form");
  }
}
