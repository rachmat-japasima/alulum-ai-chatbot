import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { VersionHistory } from "@/features/knowledge/version-history";
import { knowledgePageContext } from "../../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Riwayat Versi" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function KnowledgeVersionsPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!UUID_PATTERN.test(id)) notFound();

  return (
    <PermissionGate permission="knowledge.read">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat riwayat versi…" />}
      >
        <HistoryContent documentId={id} />
      </Suspense>
    </PermissionGate>
  );
}

async function HistoryContent({ documentId }: { documentId: string }) {
  const { session, units } = await knowledgePageContext();
  return (
    <VersionHistory
      documentId={documentId}
      permissions={session.permissions}
      units={units}
    />
  );
}
