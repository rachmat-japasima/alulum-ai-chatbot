"use client";

import { useState } from "react";
import Link from "next/link";
import { ArrowLeft, Download, History } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { Permission } from "@/lib/auth/types.ts";
import {
  downloadSource,
  getDocument,
  hasPermission,
  listVersions,
  type KnowledgeUnit,
  type KnowledgeVersionSummary,
} from "@/lib/api/knowledge.ts";
import {
  formatDateTime,
  formatValidity,
  knowledgeErrorCopy,
  shortHash,
  versionFileMeta,
} from "./format.ts";
import {
  AlertBox,
  EmptyPanel,
  ErrorPanel,
  LoadingPanel,
  StatusBadge,
  Toast,
  useAsync,
} from "./ui.tsx";

export function VersionHistory({
  documentId,
  permissions,
  units,
}: {
  documentId: string;
  permissions: Permission[];
  units: KnowledgeUnit[];
}) {
  const { state, reload } = useAsync(`history:${documentId}`, async () => {
    const [doc, page] = await Promise.all([
      getDocument(documentId),
      listVersions(documentId, { limit: 100, offset: 0 }),
    ]);
    return { doc, page };
  });
  const [toast, setToast] = useState<{
    message: string;
    tone: "success" | "warning" | "danger";
  } | null>(null);
  const canRead = hasPermission(permissions, "knowledge.read");

  if (state.status === "loading") {
    return <LoadingPanel label="Memuat riwayat versi…" />;
  }
  if (state.status === "error") {
    return (
      <ErrorPanel
        title="Riwayat versi tidak dapat dimuat"
        message={knowledgeErrorCopy(state.error)}
        onRetry={reload}
        backHref={`/knowledge/${documentId}`}
      />
    );
  }

  const { doc, page } = state.data;
  const unitName =
    units.find((unit) => unit.id === doc.education_unit_id)?.name ??
    "Unit tidak tersedia";

  function download(version: KnowledgeVersionSummary) {
    if (!canRead) return;
    void (async () => {
      try {
        const result = await downloadSource(documentId, version.id);
        const url = URL.createObjectURL(result.blob);
        const anchor = window.document.createElement("a");
        anchor.href = url;
        anchor.download = result.filename;
        window.document.body.appendChild(anchor);
        anchor.click();
        anchor.remove();
        URL.revokeObjectURL(url);
      } catch (error) {
        setToast({ message: knowledgeErrorCopy(error), tone: "danger" });
      }
    })();
  }

  return (
    <div className="space-y-6 pb-20 sm:pb-0">
      <Link
        href={`/knowledge/${doc.id}`}
        className={cn(
          buttonVariants({ variant: "ghost", size: "sm" }),
          "h-11 min-w-11",
        )}
      >
        <ArrowLeft aria-hidden />
        Kembali ke detail
      </Link>

      <PageHeader
        title={doc.title}
        description={`Riwayat versi · ${unitName} · ${page.pagination.total} versi`}
        actions={
          <Link
            href={`/knowledge/${doc.id}`}
            className={cn(
              buttonVariants({ variant: "outline", size: "sm" }),
              "h-11 min-w-11",
            )}
          >
            <History aria-hidden />
            Detail dokumen
          </Link>
        }
      />

      {toast ? (
        <Toast
          message={toast.message}
          tone={toast.tone}
          onClose={() => setToast(null)}
        />
      ) : null}

      <AlertBox tone="info" title="Perilaku yang dijaga">
        Hanya versi Dipublikasikan yang aktif. Versi review atau disetujui dapat
        hidup berdampingan sebagai versi kerja dan tidak mengubah konten aktif.
        Berkas sumber pada semua status tetap dapat diunduh selama akun memiliki
        izin baca.
      </AlertBox>

      {doc.published_version ? (
        <AlertBox tone="success" title="Konten aktif saat ini">
          v{doc.published_version.version_number} ·{" "}
          {versionFileMeta(
            doc.published_version.original_filename,
            doc.published_version.mime_type,
            doc.published_version.size_bytes,
            doc.published_version.version_number,
          )}{" "}
          · dipublikasikan {formatDateTime(doc.published_version.published_at)}.
        </AlertBox>
      ) : (
        <AlertBox tone="info" title="Belum ada konten aktif">
          Publikasi eksplisit diperlukan sebelum versi dipakai retrieval.
        </AlertBox>
      )}

      {page.versions.length === 0 ? (
        <EmptyPanel
          title="Belum ada versi"
          description="Versi muncul setelah berkas sumber diunggah."
        />
      ) : (
        <>
          <div className="hidden overflow-hidden rounded-xl border bg-card shadow-sm lg:block">
            <table className="w-full text-sm">
              <caption className="sr-only">
                Riwayat versi dokumen, terbaru lebih dahulu.
              </caption>
              <thead className="border-b bg-muted/40 text-left text-xs text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Versi
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Status
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Tanggal
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Hash
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Aktor
                  </th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    Aksi
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {page.versions.map((version) => (
                  <tr key={version.id} className="align-top hover:bg-muted/30">
                    <td className="px-4 py-3">
                      <Link
                        href={`/knowledge/${doc.id}/versions/${version.id}`}
                        className="font-medium underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        v{version.version_number}
                      </Link>
                      <p className="mt-1 text-xs text-muted-foreground">
                        {versionFileMeta(
                          version.original_filename,
                          version.mime_type,
                          version.size_bytes,
                          version.version_number,
                        )}
                      </p>
                    </td>
                    <td className="px-4 py-3">
                      <StatusBadge status={version.status} />
                    </td>
                    <td className="px-4 py-3 text-xs text-muted-foreground">
                      <p>Dibuat {formatDateTime(version.created_at)}</p>
                      {version.approved_at ? (
                        <p>Disetujui {formatDateTime(version.approved_at)}</p>
                      ) : null}
                      {version.published_at ? (
                        <p>Terbit {formatDateTime(version.published_at)}</p>
                      ) : null}
                      <p>
                        {formatValidity(version.valid_from, version.valid_until)}
                      </p>
                    </td>
                    <td className="px-4 py-3">
                      <HashValue hash={version.content_sha256} />
                    </td>
                    <td className="px-4 py-3 text-xs text-muted-foreground">
                      <p>Unggah: {version.created_by_display_name}</p>
                      <p>Review: {version.reviewed_by_display_name ?? "—"}</p>
                      <p>Terbit: {version.published_by_display_name ?? "—"}</p>
                    </td>
                    <td className="px-4 py-3">
                      <div className="flex flex-wrap gap-2">
                        <Link
                          href={`/knowledge/${doc.id}/versions/${version.id}`}
                          className={cn(
                            buttonVariants({ variant: "outline", size: "sm" }),
                            "h-11 min-w-11",
                          )}
                        >
                          Lihat
                        </Link>
                        {canRead ? (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-11 min-w-11"
                            onClick={() => download(version)}
                          >
                            <Download aria-hidden />
                            Sumber
                          </Button>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <ul className="space-y-3 lg:hidden">
            {page.versions.map((version) => (
              <li
                key={version.id}
                className="rounded-xl border bg-card p-4 shadow-sm"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Link
                    href={`/knowledge/${doc.id}/versions/${version.id}`}
                    className="text-sm font-semibold underline-offset-4 hover:underline"
                  >
                    v{version.version_number}
                  </Link>
                  <StatusBadge status={version.status} />
                </div>
                <p className="mt-2 text-xs text-muted-foreground">
                  {versionFileMeta(
                    version.original_filename,
                    version.mime_type,
                    version.size_bytes,
                    version.version_number,
                  )}
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  Hash <HashValue hash={version.content_sha256} />
                </p>
                <p className="mt-1 text-xs text-muted-foreground">
                  Unggah {version.created_by_display_name} ·{" "}
                  {formatDateTime(version.created_at)}
                </p>
                <p className="text-xs text-muted-foreground">
                  Review {version.reviewed_by_display_name ?? "—"} · Terbit{" "}
                  {version.published_by_display_name ?? "—"}
                </p>
                <div className="mt-3 flex flex-wrap gap-2">
                  <Link
                    href={`/knowledge/${doc.id}/versions/${version.id}`}
                    className={cn(
                      buttonVariants({ variant: "outline", size: "sm" }),
                      "h-11 min-w-11",
                    )}
                  >
                    Lihat
                  </Link>
                  {canRead ? (
                    <Button
                      variant="ghost"
                      size="sm"
                      className="h-11 min-w-11"
                      onClick={() => download(version)}
                    >
                      <Download aria-hidden />
                      Sumber
                    </Button>
                  ) : null}
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function HashValue({ hash }: { hash: string | null }) {
  return (
    <span className="font-mono text-xs" title={hash ?? undefined}>
      <span aria-hidden>{shortHash(hash)}</span>
      <span className="sr-only">{hash ?? "Hash tidak tersedia"}</span>
    </span>
  );
}
