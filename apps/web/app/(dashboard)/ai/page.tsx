import type { Metadata } from "next";
import { Settings2 } from "lucide-react";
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

export const metadata: Metadata = { title: "Konfigurasi AI" };

const configuration = [
  ["Penyedia LLM utama", "Belum dikonfigurasi"],
  ["Model", "Belum dipilih"],
  ["Penyedia fallback", "Belum dikonfigurasi"],
  ["Koneksi WhatsApp (WAHA)", "Belum terhubung"],
  ["Penyimpanan objek (R2)", "Belum dikonfigurasi"],
] as const;

export default function AiConfigurationPage() {
  return (
    <PermissionGate permission="settings.manage">
      <div className="space-y-6">
        <PageHeader
          title="Konfigurasi AI"
          description="Status penyedia model dan integrasi kanal. Kredensial tidak pernah dikirim ke browser."
        />

        <Card>
          <CardHeader>
            <CardTitle>Ringkasan konfigurasi</CardTitle>
            <CardDescription>
              Nilai rahasia bersifat hanya-tulis dan ditampilkan dalam bentuk
              tersamarkan setelah disimpan.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <dl className="divide-y rounded-lg border">
              {configuration.map(([label, value]) => (
                <div
                  key={label}
                  className="flex flex-wrap items-center justify-between gap-2 px-4 py-3"
                >
                  <dt className="text-sm">{label}</dt>
                  <dd className="text-sm text-muted-foreground">{value}</dd>
                </div>
              ))}
            </dl>
            <p className="mt-4 flex items-start gap-2 text-xs text-muted-foreground">
              <Settings2 className="mt-0.5 size-3.5 shrink-0" aria-hidden />
              Pengaturan penyedia dan kredensial akan tersedia setelah kontrak
              konfigurasi dari Go API ditetapkan.
            </p>
          </CardContent>
        </Card>

        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <Badge variant="outline">Hanya baca pada fondasi ini</Badge>
          <span>Perubahan konfigurasi penyedia wajib tercatat pada log audit.</span>
        </div>
      </div>
    </PermissionGate>
  );
}
