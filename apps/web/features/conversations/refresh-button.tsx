"use client";

import { useRouter } from "next/navigation";
import { useTransition } from "react";
import { RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";

export function RefreshButton({ label = "Coba lagi" }: { label?: string }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  return (
    <Button
      variant="outline"
      size="sm"
      className="h-11 min-w-11"
      loading={pending}
      loadingText="Memuat..."
      onClick={() => startTransition(() => router.refresh())}
    >
      <RefreshCw aria-hidden />
      {label}
    </Button>
  );
}
