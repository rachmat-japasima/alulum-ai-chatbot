"use client";

import { useRouter } from "next/navigation";
import { RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";

export function RefreshButton({ label = "Coba lagi" }: { label?: string }) {
  const router = useRouter();
  return (
    <Button
      variant="outline"
      size="sm"
      className="h-11 min-w-11 sm:h-8"
      onClick={() => router.refresh()}
    >
      <RefreshCw aria-hidden />
      {label}
    </Button>
  );
}
