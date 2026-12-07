import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { MfaForm } from "@/features/auth/mfa-form";
import { getRequestSession } from "@/lib/auth/server-auth";

export const metadata: Metadata = { title: "Aktifkan MFA" };
export const dynamic = "force-dynamic";

export default async function MfaSetupPage({
  searchParams,
}: {
  searchParams: Promise<{ onboarding?: string }>;
}) {
  const session = await getRequestSession();
  if (!session) redirect("/login");
  const { onboarding } = await searchParams;
  if (session.user.twoFactorEnabled && onboarding !== "1")
    redirect("/dashboard");

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-xl items-center px-6 py-12">
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <h1 className="text-2xl font-semibold">Aktifkan MFA</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Autentikasi dua faktor wajib sebelum akses dashboard diberikan.
        </p>
        <div className="mt-6">
          {session.user.twoFactorEnabled ? (
            <p className="text-sm text-muted-foreground">
              MFA sudah aktif. Kembali ke halaman aktivasi untuk menyelesaikan
              onboarding.
            </p>
          ) : (
            <MfaForm mode="enroll" onboarding={onboarding === "1"} />
          )}
        </div>
      </div>
    </main>
  );
}
