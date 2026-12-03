import type { Metadata } from "next";
import { BookOpen } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";

export const metadata: Metadata = { title: "Basis Pengetahuan" };

const lifecycle = [
  { label: "Draf", variant: "outline" as const },
  { label: "Diproses", variant: "secondary" as const },
  { label: "Menunggu tinjauan", variant: "warning" as const },
  { label: "Dipublikasikan", variant: "success" as const },
  { label: "Gagal", variant: "destructive" as const },
  { label: "Diarsipkan", variant: "outline" as const },
];

export default function KnowledgePage() {
  return (
    <PermissionGate permission="knowledge.read">
      <div className="space-y-6">
        <PageHeader
          title="Basis Pengetahuan"
          description="Dokumen sumber, versi, dan status publikasi yang dipakai untuk jawaban AI."
        />

        <Card>
          <CardHeader>
            <CardTitle>Siklus hidup dokumen</CardTitle>
            <CardDescription>
              Hanya versi berstatus dipublikasikan yang boleh dipakai
              retrieval.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <ul className="flex flex-wrap gap-2">
              {lifecycle.map((state) => (
                <li key={state.label}>
                  <Badge variant={state.variant}>{state.label}</Badge>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>

        <EmptyState
          icon={<BookOpen className="size-8" />}
          title="Belum ada dokumen"
          description="Unggah, ekstraksi, tinjauan, dan publikasi akan tersedia setelah kontrak API pengetahuan dan penyimpanan objek siap."
        />
      </div>
    </PermissionGate>
  );
}
