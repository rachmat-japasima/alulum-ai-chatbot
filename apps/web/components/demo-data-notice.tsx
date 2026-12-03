import { FlaskConical } from "lucide-react";

export function DemoDataNotice() {
  return (
    <p className="flex items-start gap-2 rounded-lg border border-dashed bg-muted/40 p-3 text-xs text-muted-foreground">
      <FlaskConical className="mt-0.5 size-3.5 shrink-0" aria-hidden />
      <span>
        Data contoh untuk pengembangan UI. Isi di bawah bukan data produksi dan
        akan diganti oleh respons Go API.
      </span>
    </p>
  );
}
