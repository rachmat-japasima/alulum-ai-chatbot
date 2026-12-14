import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { DocumentDetail } from "@/features/knowledge/document-detail";
import { knowledgePageContext } from "../context";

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
        fallback={<div className="h-96 animate-pulse rounded-xl border bg-card" />}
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
      permissions={session.permissions}
      units={units}
    />
  );
}
