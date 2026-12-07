"use client";

import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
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
  type EducationUnit,
} from "@/lib/api/conversations";

export function CreateConversationForm({
  units,
  unitsFailed = false,
}: {
  units: EducationUnit[];
  unitsFailed?: boolean;
}) {
  const router = useRouter();
  const [unitId, setUnitId] = useState(units[0]?.id ?? "");
  const [title, setTitle] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const unavailable = unitsFailed || units.length === 0;
  const disabled = pending || unavailable;
  const selectedUnitId = unitId || units[0]?.id || "";

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (disabled || !selectedUnitId) return;

    setPending(true);
    setError(null);
    try {
      const conversation = await createConversation({
        education_unit_id: selectedUnitId,
        ...(title.trim() ? { title: title.trim() } : {}),
      });
      router.push(`/conversations/${conversation.id}`);
      router.refresh();
    } catch (caught) {
      setError(conversationCreateErrorMessage(caught));
    } finally {
      setPending(false);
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
              className="flex h-9 w-full rounded-md border border-input bg-card px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
            >
              {selectedUnitId === "" ? (
                <option value="">
                  {unitsFailed
                    ? "Unit tidak dapat dimuat"
                    : "Belum ada unit aktif"}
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
            />
          </div>

          <Button type="submit" disabled={disabled} className="sm:w-auto">
            {pending ? "Membuat..." : "Buat percakapan"}
          </Button>
        </form>

        {error ? (
          <p role="alert" className="mt-3 text-sm text-destructive">
            {error}
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}
