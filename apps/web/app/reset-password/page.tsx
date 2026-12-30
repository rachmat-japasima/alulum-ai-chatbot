import type { Metadata } from "next";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { PasswordResetForm } from "@/features/auth/password-reset-form";

export const metadata: Metadata = { title: "Atur ulang kata sandi" };
export const dynamic = "force-dynamic";

export default async function ResetPasswordPage({
  searchParams,
}: {
  searchParams: Promise<{ token?: string }>;
}) {
  const { token } = await searchParams;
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
        <h1 className="text-2xl font-semibold">Atur ulang kata sandi</h1>
        {token ? (
          <div className="mt-6">
            <PasswordResetForm token={token} />
          </div>
        ) : (
          <p role="alert" className="mt-4 text-sm text-destructive">
            Tautan pemulihan tidak valid.
          </p>
        )}
      </div>
    </main>
  );
}
