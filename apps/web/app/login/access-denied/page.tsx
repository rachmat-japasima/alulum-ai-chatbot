import type { Metadata } from "next";
import { logout } from "../actions";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";

export const metadata: Metadata = { title: "Akses ditolak" };
export const dynamic = "force-dynamic";

export default async function AccessDeniedPage({
  searchParams,
}: {
  searchParams: Promise<{ reason?: string }>;
}) {
  const { reason } = await searchParams;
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
        <h1 className="text-2xl font-semibold">Akses aplikasi belum tersedia</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          {reason === "onboarding"
            ? "Onboarding akun belum diselesaikan oleh administrator."
            : "Akun ini tidak memiliki identitas aplikasi yang aktif atau diizinkan."}
        </p>
        <form action={logout} className="mt-6">
          <Button type="submit" className="h-11 w-full">Keluar</Button>
        </form>
      </div>
    </main>
  );
}
