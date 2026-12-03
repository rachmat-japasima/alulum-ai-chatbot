import Link from "next/link";
import { FileQuestion } from "lucide-react";
import { buttonVariants } from "@/components/ui/button";

export default function NotFound() {
  return (
    <main className="flex min-h-dvh items-center justify-center p-6">
      <div className="w-full max-w-md rounded-xl border bg-card p-8 text-center">
        <FileQuestion className="mx-auto size-10 text-muted-foreground" aria-hidden />
        <h1 className="mt-4 text-lg font-semibold">Halaman tidak ditemukan</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Alamat yang Anda buka tidak tersedia atau sudah dipindahkan.
        </p>
        <Link
          href="/dashboard"
          className={`${buttonVariants()} mt-6`}
        >
          Kembali ke ringkasan
        </Link>
      </div>
    </main>
  );
}
