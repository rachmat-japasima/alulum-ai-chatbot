import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { UploadFlow } from "@/features/knowledge/upload-flow";
import { creatableKnowledgeUnits } from "@/lib/api/knowledge";
import { knowledgePageContext } from "../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Unggah Dokumen" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function KnowledgeUploadPage({
  searchParams,
}: {
  searchParams: Promise<{ document?: string }>;
}) {
  const { document } = await searchParams;
  if (document && !UUID_PATTERN.test(document)) notFound();

  return (
    <PermissionGate permission="knowledge.create">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat formulir unggah…" />}
      >
        <UploadContent documentId={document} />
      </Suspense>
    </PermissionGate>
  );
}

async function UploadContent({ documentId }: { documentId?: string }) {
  const { session, units } = await knowledgePageContext();
  return (
    <UploadFlow
      units={creatableKnowledgeUnits(session.roles, units)}
      documentId={documentId}
    />
  );
}
