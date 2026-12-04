import type { Metadata } from "next";
import { Users } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import {
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { StaffInviteForm } from "@/features/auth/staff-invite-form";
import { MfaRecoveryForm } from "@/features/auth/mfa-recovery-form";
import { StaffStatusForm } from "@/features/auth/staff-status-form";
import { requireApplicationSession } from "@/lib/auth/application-session";

export const metadata: Metadata = { title: "Pengguna & Peran" };

const concepts = [
  {
    title: "Peran",
    description:
      "Kumpulan tanggung jawab. Satu pengguna dapat memiliki beberapa peran.",
  },
  {
    title: "Izin",
    description:
      "Tindakan yang boleh dilakukan, misalnya membaca percakapan atau mempublikasikan pengetahuan.",
  },
  {
    title: "Cakupan",
    description:
      "Unit tempat izin berlaku: sistem, semua unit, unit terpilih, atau satu unit.",
  },
];

export default async function UsersPage() {
  const session = await requireApplicationSession();
  const canInvite = session.roles.some(
    (role) => role.role_key === "super_admin" && role.scope_type === "system",
  );
  return (
    <PermissionGate permission="users.read">
      <div className="space-y-6">
        <PageHeader
          title="Pengguna & Peran"
          description="Kelola akses berdasarkan peran, izin, dan cakupan unit. Penegakan otorisasi tetap di Go API."
        />
        {canInvite ? <StaffInviteForm /> : null}
        {canInvite ? <MfaRecoveryForm /> : null}
        {canInvite ? <StaffStatusForm /> : null}

        <div className="grid gap-4 md:grid-cols-3">
          {concepts.map((concept) => (
            <Card key={concept.title}>
              <CardHeader>
                <CardTitle>{concept.title}</CardTitle>
                <CardDescription>{concept.description}</CardDescription>
              </CardHeader>
            </Card>
          ))}
        </div>

        <EmptyState
          icon={<Users className="size-8" />}
          title="Data pengguna belum tersedia"
          description="Daftar pengguna, penugasan peran, dan pratinjau izin efektif akan tampil setelah endpoint akses dari Go API tersedia."
        />
      </div>
    </PermissionGate>
  );
}
