import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { DocumentDetail } from "@/features/knowledge/document-detail";
import { knowledgePageContext } from "../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Detail Dokumen" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function KnowledgeDocumentPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!UUID_PATTERN.test(id)) notFound();

  return (
    <PermissionGate permission="knowledge.read">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat detail dokumen…" />}
      >
        <DetailContent documentId={id} />
      </Suspense>
    </PermissionGate>
  );
}

async function DetailContent({ documentId }: { documentId: string }) {
  const { session, units } = await knowledgePageContext();
  return (
    <DocumentDetail
      documentId={documentId}
      roles={session.roles}
      units={units}
    />
  );
}
