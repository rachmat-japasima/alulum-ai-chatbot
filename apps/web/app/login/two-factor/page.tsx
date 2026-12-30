import type { Metadata } from "next";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { MfaForm } from "@/features/auth/mfa-form";

export const metadata: Metadata = { title: "Verifikasi MFA" };
export const dynamic = "force-dynamic";

export default function TwoFactorPage() {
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
        <h1 className="text-2xl font-semibold">Verifikasi MFA</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Masukkan kode authenticator atau kode pemulihan sekali pakai.
        </p>
        <div className="mt-6"><MfaForm mode="challenge" /></div>
      </div>
    </main>
  );
}
