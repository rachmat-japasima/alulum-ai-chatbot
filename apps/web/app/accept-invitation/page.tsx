import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { InvitationOnboardingForm } from "@/features/auth/invitation-onboarding-form";
import { getRequestSession } from "@/lib/auth/server-auth";

export const metadata: Metadata = { title: "Aktivasi akun" };
export const dynamic = "force-dynamic";

export default async function AcceptInvitationPage() {
  const session = await getRequestSession();
  if (!session) redirect("/login");
  if (!session.user.emailVerified)
    redirect("/login/access-denied?reason=verification");

  return (
    <main className="relative mx-auto flex min-h-dvh w-full max-w-lg items-center px-6 py-12">
      <ThemeToggle className="absolute right-4 top-4" />
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <BrandLogo
          variant="horizontal"
          alt="Al-Ulum Terpadu"
          className="mb-5 h-9 w-auto"
          priority
        />
        <h1 className="text-2xl font-semibold">Aktivasi akun staf</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Email Anda sudah terverifikasi. Selesaikan kata sandi dan MFA sebelum
          mengakses data sekolah.
        </p>
        <div className="mt-6">
          <InvitationOnboardingForm
            mode={session.user.twoFactorEnabled ? "complete" : "password"}
          />
        </div>
      </div>
    </main>
  );
}
