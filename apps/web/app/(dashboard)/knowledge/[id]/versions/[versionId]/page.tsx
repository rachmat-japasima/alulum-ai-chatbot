import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { VersionWorkspace } from "@/features/knowledge/version-workspace";
import { knowledgePageContext } from "../../../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Ekstraksi Versi" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function KnowledgeVersionPage({
  params,
}: {
  params: Promise<{ id: string; versionId: string }>;
}) {
  const { id, versionId } = await params;
  if (!UUID_PATTERN.test(id) || !UUID_PATTERN.test(versionId)) notFound();

  return (
    <PermissionGate permission="knowledge.read">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat ekstraksi versi…" />}
      >
        <WorkspaceContent documentId={id} versionId={versionId} />
      </Suspense>
    </PermissionGate>
  );
}

async function WorkspaceContent({
  documentId,
  versionId,
}: {
  documentId: string;
  versionId: string;
}) {
  const { session } = await knowledgePageContext();
  return (
    <VersionWorkspace
      documentId={documentId}
      versionId={versionId}
      roles={session.roles}
      userId={session.user.id}
    />
  );
}
