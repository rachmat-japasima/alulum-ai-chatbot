import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { LoadingRegion, SkeletonForm, SkeletonPageHeader, SkeletonRows } from "@/components/ui/skeleton";
import { DocumentList } from "@/features/knowledge/document-list";
import { knowledgePageContext } from "./context";

export const metadata: Metadata = { title: "Basis Pengetahuan" };

export default function KnowledgePage() {
  return (
    <PermissionGate permission="knowledge.read">
      <Suspense fallback={<KnowledgeListSkeleton />}>
        <KnowledgeList />
      </Suspense>
    </PermissionGate>
  );
}

async function KnowledgeList() {
  const { session, units } = await knowledgePageContext();
  return <DocumentList permissions={session.permissions} units={units} />;
}

function KnowledgeListSkeleton() {
  return (
    <LoadingRegion label="Memuat daftar dokumen…" className="space-y-6">
      <SkeletonPageHeader />
      <SkeletonForm fields={2} />
      <SkeletonRows rows={5} />
    </LoadingRegion>
  );
}
