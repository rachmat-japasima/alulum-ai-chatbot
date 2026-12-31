import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { MfaForm } from "@/features/auth/mfa-form";
import type { MfaRoleHint } from "@/features/auth/mfa-policy-ui";
import { getApplicationSessionState } from "@/lib/auth/application-session";
import { rolesRequireMfa } from "@/lib/auth/mfa-policy";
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

  // UI hint only; Go remains the authority on onboarding completion.
  const applicationState = await getApplicationSessionState();
  const roleHint: MfaRoleHint =
    applicationState.status === "authenticated"
      ? rolesRequireMfa(applicationState.session.roles)
        ? "required"
        : "optional"
      : applicationState.status === "onboarding_required"
        ? "optional"
        : applicationState.status === "mfa_required"
          ? "required"
          : "unknown";

  return (
    <main className="relative mx-auto flex min-h-dvh w-full max-w-xl items-center px-6 py-12">
      <ThemeToggle className="absolute right-4 top-4" />
      <div className="w-full rounded-xl border bg-card p-6 shadow-sm">
        <BrandLogo
          variant="horizontal"
          alt="Al-Ulum Terpadu"
          className="mb-5 h-9 w-auto"
          priority
        />
        <h1 className="text-2xl font-semibold">Aktifkan MFA</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Selesaikan langkah keamanan akun untuk melanjutkan.
        </p>
        <div className="mt-6">
          {session.user.twoFactorEnabled ? (
            <p className="text-sm text-muted-foreground">
              MFA sudah aktif. Kembali ke halaman aktivasi untuk menyelesaikan
              onboarding.
            </p>
          ) : (
            <MfaForm
              mode="enroll"
              onboarding={onboarding === "1"}
              roleHint={roleHint}
              optionalOnboarding={onboarding === "1"}
            />
          )}
        </div>
      </div>
    </main>
  );
}
