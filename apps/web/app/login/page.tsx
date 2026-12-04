import type { Metadata } from "next";
import Link from "next/link";
import { redirect } from "next/navigation";
import { BookOpenCheck, ShieldCheck, Waypoints } from "lucide-react";
import { LoginForm } from "@/features/auth/login-form";
import { getApplicationSessionState } from "@/lib/auth/application-session";

export const metadata: Metadata = { title: "Masuk" };
export const dynamic = "force-dynamic";

const highlights = [
  {
    icon: Waypoints,
    title: "Satu alur layanan",
    description:
      "Percakapan WhatsApp, tinjauan pengetahuan, dan pemantauan operasional dalam satu dashboard.",
  },
  {
    icon: BookOpenCheck,
    title: "Jawaban bersumber",
    description:
      "Hanya pengetahuan yang sudah ditinjau dan dipublikasikan yang dipakai sebagai rujukan.",
  },
  {
    icon: ShieldCheck,
    title: "Akses sesuai peran",
    description:
      "Setiap pengguna hanya melihat data dan tindakan sesuai izin serta cakupan unitnya.",
  },
];

export default async function LoginPage() {
  const state = await getApplicationSessionState();
  if (state.status === "authenticated") {
    redirect("/dashboard");
  }
  if (state.status === "mfa_required") {
    redirect("/login/mfa-setup");
  }
  if (state.status === "onboarding_required") {
    redirect("/login/access-denied?reason=onboarding");
  }
  if (state.status === "forbidden") {
    redirect("/login/access-denied?reason=forbidden");
  }

  return (
    <div className="grid min-h-dvh lg:grid-cols-2">
      <aside className="hidden flex-col justify-between bg-sidebar p-10 text-sidebar-foreground lg:flex">
        <div className="flex items-center gap-3">
          <div className="flex size-10 items-center justify-center rounded-xl bg-white/10 text-sm font-bold">
            AU
          </div>
          <div>
            <p className="font-semibold leading-tight">Al-Ulum</p>
            <p className="text-xs text-sidebar-muted">Layanan Pendidikan</p>
          </div>
        </div>

        <div className="max-w-md">
          <h2 className="text-3xl font-semibold tracking-tight">
            Layanan pendidikan yang terhubung dan dapat ditelusuri.
          </h2>
          <ul className="mt-8 space-y-5">
            {highlights.map((highlight) => {
              const Icon = highlight.icon;
              return (
                <li key={highlight.title} className="flex gap-3">
                  <Icon
                    className="mt-0.5 size-5 shrink-0 text-sidebar-muted"
                    aria-hidden
                  />
                  <div>
                    <p className="text-sm font-medium">{highlight.title}</p>
                    <p className="mt-0.5 text-sm text-sidebar-muted">
                      {highlight.description}
                    </p>
                  </div>
                </li>
              );
            })}
          </ul>
        </div>

        <p className="text-xs text-sidebar-muted">
          MVP Customer Service · WhatsApp
        </p>
      </aside>

      <main className="flex items-center justify-center p-6 sm:p-10">
        <div className="w-full max-w-sm">
          <div className="mb-8 flex items-center gap-3 lg:hidden">
            <div className="flex size-10 items-center justify-center rounded-xl bg-primary text-sm font-bold text-primary-foreground">
              AU
            </div>
            <div>
              <p className="font-semibold leading-tight">Al-Ulum</p>
              <p className="text-xs text-muted-foreground">
                Layanan Pendidikan
              </p>
            </div>
          </div>

          <h1 className="text-2xl font-semibold tracking-tight">
            Masuk ke dashboard
          </h1>
          <p className="mt-2 text-sm text-muted-foreground">
            Gunakan akun internal yang diberikan administrator sekolah.
          </p>

          <div className="mt-8">
            <LoginForm />
          </div>
          <Link
            href="/login/forgot-password"
            className="mt-4 block text-center text-sm underline"
          >
            Lupa kata sandi
          </Link>

          <p className="mt-6 rounded-lg border border-dashed bg-muted/40 p-3 text-xs text-muted-foreground">
            Akun hanya dibuat melalui bootstrap atau undangan administrator.
          </p>
        </div>
      </main>
    </div>
  );
}
