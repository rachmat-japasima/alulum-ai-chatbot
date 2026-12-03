"use client";

import { useEffect } from "react";
import { AlertTriangle } from "lucide-react";
import { Button } from "@/components/ui/button";

export default function ErrorPage({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error(error);
  }, [error]);

  return (
    <main className="flex min-h-dvh items-center justify-center p-6">
      <div className="w-full max-w-md rounded-xl border bg-card p-8 text-center">
        <AlertTriangle className="mx-auto size-10 text-destructive" aria-hidden />
        <h1 className="mt-4 text-lg font-semibold">Terjadi kesalahan</h1>
        <p className="mt-2 text-sm text-muted-foreground">
          Halaman gagal dimuat. Coba lagi; jika masalah berlanjut, hubungi
          administrator sistem.
        </p>
        {error.digest ? (
          <p className="mt-3 font-mono text-xs text-muted-foreground">
            Referensi: {error.digest}
          </p>
        ) : null}
        <Button className="mt-6" onClick={reset}>
          Coba lagi
        </Button>
      </div>
    </main>
  );
}
