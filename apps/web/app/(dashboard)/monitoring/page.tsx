import type { Metadata } from "next";
import { Activity, Bot, Database, HardDrive, Layers } from "lucide-react";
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

export const metadata: Metadata = { title: "Pemantauan Sistem" };

const services = [
  { label: "API utama", hint: "Go + Gin", icon: Database },
  { label: "Agent runtime", hint: "Python ADK", icon: Bot },
  { label: "Database", hint: "PostgreSQL + pgvector", icon: HardDrive },
  { label: "Antrean & cache", hint: "Redis", icon: Layers },
];

export default function MonitoringPage() {
  return (
    <PermissionGate permission="monitoring.read">
      <div className="space-y-6">
        <PageHeader
          title="Pemantauan Sistem"
          description="Kesehatan layanan, status koneksi, dan metrik operasional dasar."
        />

        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {services.map((service) => {
            const Icon = service.icon;
            return (
              <Card key={service.label}>
                <CardHeader className="flex-row items-start justify-between gap-2">
                  <div className="min-w-0">
                    <CardTitle>{service.label}</CardTitle>
                    <CardDescription>{service.hint}</CardDescription>
                  </div>
                  <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                    <Icon className="size-4" aria-hidden />
                  </div>
                </CardHeader>
                <CardContent className="flex items-center justify-between gap-2">
                  <span className="text-sm text-muted-foreground">
                    Tidak diketahui
                  </span>
                  <Badge variant="outline">Menunggu backend</Badge>
                </CardContent>
              </Card>
            );
          })}
        </div>

        <Card>
          <CardHeader className="flex-row items-center gap-3">
            <div className="flex size-9 items-center justify-center rounded-lg bg-muted text-muted-foreground">
              <Activity className="size-4" aria-hidden />
            </div>
            <div>
              <CardTitle>Metrik belum tersedia</CardTitle>
              <CardDescription>
                Latensi, tingkat kesalahan, dan utilisasi akan tampil setelah
                endpoint kesehatan dan metrik dari Go API tersedia.
              </CardDescription>
            </div>
          </CardHeader>
        </Card>
      </div>
    </PermissionGate>
  );
}
