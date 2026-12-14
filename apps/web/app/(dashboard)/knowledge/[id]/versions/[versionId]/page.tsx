import { Suspense } from "react";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { VersionWorkspace } from "@/features/knowledge/version-workspace";
import { knowledgePageContext } from "../../../context";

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
        fallback={<div className="h-96 animate-pulse rounded-xl border bg-card" />}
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
      permissions={session.permissions}
      userId={session.user.id}
    />
  );
}
