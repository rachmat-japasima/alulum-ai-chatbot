import type { Metadata } from "next";
import { LogOut, ShieldCheck, UserRound } from "lucide-react";
import { logout } from "@/app/login/actions";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { SubmitButton } from "@/components/ui/submit-button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ChangePasswordForm } from "@/features/auth/change-password-form";
import { MfaForm } from "@/features/auth/mfa-form";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { getRequestSession } from "@/lib/auth/server-auth";
import { formatDateTime } from "@/lib/api/conversations";

export const metadata: Metadata = { title: "Profil" };
export const dynamic = "force-dynamic";

export default async function ProfilePage() {
  const session = await requireApplicationSession();
  const authSession = await getRequestSession();
  const mfaEnabled = authSession?.user.twoFactorEnabled === true;

  return (
    <div className="space-y-6">
      <PageHeader
        title="Profil"
        description="Kelola identitas akun, kata sandi, dan keamanan sesi Anda."
      />

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <UserRound className="size-4" aria-hidden />
              Identitas akun
            </CardTitle>
            <CardDescription>
              Informasi akun yang dipakai untuk mengakses dashboard.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <dl className="divide-y rounded-lg border text-sm">
              <div className="grid gap-1 px-4 py-3 sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-3">
                <dt className="text-muted-foreground">Nama</dt>
                <dd className="min-w-0 break-words font-medium">
                  {session.user.name}
                </dd>
              </div>
              <div className="grid gap-1 px-4 py-3 sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-3">
                <dt className="text-muted-foreground">Email</dt>
                <dd className="min-w-0 break-all font-medium">
                  {session.user.email}
                </dd>
              </div>
              <div className="grid gap-1 px-4 py-3 sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-3">
                <dt className="text-muted-foreground">Masa sesi</dt>
                <dd className="min-w-0">
                  Aktif sampai {formatDateTime(new Date(session.expiresAt).toISOString())} WIB
                </dd>
              </div>
            </dl>

            <div>
              <h3 className="text-sm font-medium">Peran dan cakupan</h3>
              {session.roles.length === 0 ? (
                <p className="mt-2 text-sm text-muted-foreground">
                  Tidak ada peran yang tercatat untuk akun ini.
                </p>
              ) : (
                <ul className="mt-2 space-y-2">
                  {session.roles.map((role, index) => (
                    <li
                      key={`${role.role_key}-${role.scope_type}-${index}`}
                      className="rounded-lg border px-3 py-2 text-sm"
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{role.role_key}</span>
                        <Badge variant="outline">
                          {role.scope_type === "system"
                            ? "Cakupan sistem"
                            : "Cakupan unit"}
                        </Badge>
                      </div>
                      {role.education_unit_ids?.length ? (
                        <p className="mt-1 break-words text-xs text-muted-foreground">
                          Unit: {role.education_unit_ids.join(", ")}
                        </p>
                      ) : null}
                      <p className="mt-1 text-xs text-muted-foreground">
                        {role.permissions.length} izin aktif
                      </p>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Ganti kata sandi</CardTitle>
            <CardDescription>
              Masukkan kata sandi saat ini untuk memverifikasi perubahan.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <ChangePasswordForm />
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ShieldCheck className="size-4" aria-hidden />
            Keamanan akun
          </CardTitle>
          <CardDescription>
            Autentikasi dua faktor dan sesi aktif pada perangkat ini.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-6">
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-medium">Autentikasi dua faktor (MFA)</h3>
              <Badge variant={mfaEnabled ? "success" : "warning"}>
                {mfaEnabled ? "Aktif" : "Belum aktif"}
              </Badge>
            </div>
            {mfaEnabled ? (
              <p className="text-sm text-muted-foreground">
                Akun ini dilindungi kode TOTP. Kode pemulihan hanya ditampilkan
                saat pendaftaran dan tidak dapat dilihat ulang di halaman ini.
              </p>
            ) : (
              <MfaForm mode="enroll" redirectTo="/profile" />
            )}
          </div>

          <div className="flex flex-col gap-3 border-t pt-5 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h3 className="text-sm font-medium">Sesi perangkat ini</h3>
              <p className="mt-1 text-xs text-muted-foreground">
                Keluar akan mengakhiri sesi saat ini dan mengarahkan ke halaman
                masuk.
              </p>
            </div>
            <form action={logout}>
              <SubmitButton variant="outline" className="h-11">
                <LogOut aria-hidden />
                Keluar dari perangkat ini
              </SubmitButton>
            </form>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
