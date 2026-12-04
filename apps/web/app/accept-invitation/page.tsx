import type { Metadata } from "next";
import { redirect } from "next/navigation";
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
    <main className="mx-auto flex min-h-dvh w-full max-w-lg items-center px-6 py-12">
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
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
