"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  conversationCreateErrorMessage,
  createConversation,
  isAmbiguousCreateError,
  type EducationUnit,
} from "@/lib/api/conversations";
import { cn } from "@/lib/utils";
import { toast } from "@/lib/ui/toast";
import { useActionPhase } from "@/lib/ui/use-action-phase";

export function CreateConversationForm({
  units,
  unitsComplete,
}: {
  units: EducationUnit[];
  unitsComplete: boolean;
}) {
  const router = useRouter();
  const [unitId, setUnitId] = useState(units[0]?.id ?? "");
  const [title, setTitle] = useState("");
  const { phase, run } = useActionPhase();
  const pending = phase === "pending";
  const [ambiguous, setAmbiguous] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const unavailable = !unitsComplete || units.length === 0;
  const disabled = pending || unavailable || ambiguous;
  const selectedUnitId = unitsComplete ? unitId || units[0]?.id || "" : "";

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (disabled || !selectedUnitId) return;

    setError(null);
    try {
      const conversation = await run(() =>
        createConversation({
          education_unit_id: selectedUnitId,
          ...(title.trim() ? { title: title.trim() } : {}),
        }),
      );
      toast.success("Percakapan berhasil dibuat.");
      router.push(`/conversations/${conversation.id}`);
      router.refresh();
    } catch (caught) {
      let message: string;
      if (isAmbiguousCreateError(caught)) {
        // Create has no idempotency key: never auto-retry a maybe-committed request.
        setAmbiguous(true);
        message =
          "Permintaan mungkin sudah diproses. Muat ulang daftar untuk memeriksa sebelum mengirim lagi.";
      } else {
        message = conversationCreateErrorMessage(caught);
      }
      setError(message);
      toast.error(message);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Percakapan baru</CardTitle>
        <CardDescription>
          Pilih unit pendidikan, lalu mulai bertanya. Judul boleh dikosongkan.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          onSubmit={submit}
          className="flex flex-col gap-3 sm:flex-row sm:items-end"
        >
          <div className="min-w-0 flex-1 space-y-1.5">
            <label htmlFor="conversation-unit" className="text-sm font-medium">
              Unit pendidikan
            </label>
            <select
              id="conversation-unit"
              value={selectedUnitId}
              onChange={(event) => setUnitId(event.target.value)}
              disabled={disabled}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
            >
              {selectedUnitId === "" ? (
                <option value="">
                  {unitsComplete
                    ? "Belum ada unit aktif yang dapat dipakai"
                    : "Daftar unit belum lengkap"}
                </option>
              ) : (
                units.map((unit) => (
                  <option key={unit.id} value={unit.id}>
                    {unit.name}
                  </option>
                ))
              )}
            </select>
          </div>

          <div className="min-w-0 flex-1 space-y-1.5">
            <label htmlFor="conversation-title" className="text-sm font-medium">
              Judul (opsional)
            </label>
            <Input
              id="conversation-title"
              value={title}
              onChange={(event) => setTitle(event.target.value)}
              maxLength={200}
              placeholder="Percakapan baru"
              disabled={disabled}
              className="h-11"
            />
          </div>

          <Button
            type="submit"
            disabled={disabled}
            loading={pending}
            success={phase === "success"}
            loadingText="Membuat..."
            successText="Dibuat"
            className="h-11 min-w-11 sm:w-auto"
          >
            Buat percakapan
          </Button>
        </form>

        {error ? (
          <div
            role="alert"
            className="mt-3 flex flex-wrap items-center gap-3 text-sm text-destructive"
          >
            <span>{error}</span>
            {ambiguous ? (
              <Link
                href="/conversations"
                className={cn(
                  buttonVariants({ variant: "outline", size: "sm" }),
                  "h-11 min-w-11",
                )}
              >
                Muat ulang daftar
              </Link>
            ) : null}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}
