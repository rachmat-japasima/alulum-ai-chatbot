import type { Metadata } from "next";
import { MfaForm } from "@/features/auth/mfa-form";

export const metadata: Metadata = { title: "Verifikasi MFA" };
export const dynamic = "force-dynamic";

export default function TwoFactorPage() {
  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-md items-center px-6 py-12">
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <h1 className="text-2xl font-semibold">Verifikasi MFA</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Masukkan kode authenticator atau kode pemulihan sekali pakai.
        </p>
        <div className="mt-6"><MfaForm mode="challenge" /></div>
      </div>
    </main>
  );
}
