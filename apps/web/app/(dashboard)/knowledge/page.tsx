import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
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
    <div className="space-y-6" role="status">
      <span className="sr-only">Memuat daftar dokumen…</span>
      <div className="space-y-2">
        <div className="h-8 w-56 animate-pulse rounded-md bg-muted" />
        <div className="h-4 w-96 max-w-full animate-pulse rounded-md bg-muted" />
      </div>
      <div className="h-40 animate-pulse rounded-xl border bg-card" />
      <div className="h-80 animate-pulse rounded-xl border bg-card" />
    </div>
  );
}
