import Link from "next/link";
import { ShieldAlert } from "lucide-react";
import { buttonVariants } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";

export function PermissionDenied() {
  return (
    <EmptyState
      icon={<ShieldAlert className="size-8" />}
      title="Akses ditolak"
      description="Akun Anda tidak memiliki izin untuk membuka halaman ini. Hubungi administrator bila akses diperlukan."
      action={
        <Link href="/dashboard" className={buttonVariants({ variant: "outline" })}>
          Kembali ke ringkasan
        </Link>
      }
    />
  );
}
