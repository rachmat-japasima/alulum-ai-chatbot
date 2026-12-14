import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { QueueView } from "@/features/knowledge/queue-view";
import { knowledgePageContext } from "../context";

export const metadata: Metadata = { title: "Antrean Pemrosesan" };

export default function KnowledgeQueuePage() {
  return (
    <PermissionGate permission="knowledge.read">
      <Suspense
        fallback={<div className="h-96 animate-pulse rounded-xl border bg-card" />}
      >
        <QueueContent />
      </Suspense>
    </PermissionGate>
  );
}

async function QueueContent() {
  const { session, units } = await knowledgePageContext();
  return (
    <QueueView
      variant="queue"
      permissions={session.permissions}
      units={units}
    />
  );
}
