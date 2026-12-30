import type { Metadata } from "next";
import Link from "next/link";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { PasswordResetRequestForm } from "@/features/auth/password-reset-form";

export const metadata: Metadata = { title: "Pemulihan kata sandi" };
export const dynamic = "force-dynamic";

export default function ForgotPasswordPage() {
  return (
    <main className="relative mx-auto flex min-h-dvh w-full max-w-md items-center px-6 py-12">
      <ThemeToggle className="absolute right-4 top-4" />
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <BrandLogo
          variant="horizontal"
          alt="Al-Ulum Terpadu"
          className="mb-5 h-9 w-auto"
          priority
        />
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
