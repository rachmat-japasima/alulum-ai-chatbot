import type { Metadata } from "next";
import Link from "next/link";
import { PasswordResetRequestForm } from "@/features/auth/password-reset-form";

export const metadata: Metadata = { title: "Pemulihan kata sandi" };
export const dynamic = "force-dynamic";

export default function ForgotPasswordPage() {
  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-md items-center px-6 py-12">
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <h1 className="text-2xl font-semibold">Pemulihan kata sandi</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Kami akan mengirim tautan sekali pakai jika akun staf terdaftar.
        </p>
        <div className="mt-6">
          <PasswordResetRequestForm />
        </div>
        <Link
          href="/login"
          className="mt-6 block text-center text-sm underline"
        >
          Kembali masuk
        </Link>
      </div>
    </main>
  );
}
