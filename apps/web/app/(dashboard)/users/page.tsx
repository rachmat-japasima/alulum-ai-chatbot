import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { StaffInviteForm } from "@/features/auth/staff-invite-form";
import { MfaRecoveryForm } from "@/features/auth/mfa-recovery-form";
import { StaffStatusForm } from "@/features/auth/staff-status-form";
import { UsersAccess } from "@/features/admin/users-access";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { can, hasSystemScopedPermission } from "@/lib/auth/permissions";

export const metadata: Metadata = { title: "Pengguna & Peran" };

export default async function UsersPage() {
  const session = await requireApplicationSession();
  const canManage =
    can(session, "users.manage") &&
    can(session, "roles.manage") &&
    hasSystemScopedPermission(session, "users.manage") &&
    hasSystemScopedPermission(session, "roles.manage");

  return (
    <PermissionGate permission="users.read" systemAdmin>
      <div className="space-y-6">
        <UsersAccess canManage={canManage} />

        <details className="rounded-xl border bg-card p-4">
          <summary className="cursor-pointer text-sm font-semibold">
            Operasi Super Admin lain
          </summary>
          <div className="mt-4 grid gap-4 xl:grid-cols-3">
            <Card>
              <CardHeader>
                <CardTitle>Undang staf</CardTitle>
                <CardDescription>Kirim undangan aktivasi staf baru.</CardDescription>
              </CardHeader>
              <CardContent>
                <StaffInviteForm />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle>Pemulihan MFA</CardTitle>
                <CardDescription>Mulai alur pemulihan MFA Super Admin.</CardDescription>
              </CardHeader>
              <CardContent>
                <MfaRecoveryForm />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardTitle>Aktivasi / penonaktifan cepat</CardTitle>
                <CardDescription>Form status lama dipertahankan.</CardDescription>
              </CardHeader>
              <CardContent>
                <StaffStatusForm />
              </CardContent>
            </Card>
          </div>
        </details>
      </div>
    </PermissionGate>
  );
}
