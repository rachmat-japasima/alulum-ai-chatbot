import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { QueueView } from "@/features/knowledge/queue-view";
import { knowledgePageContext } from "../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Antrean Pemrosesan" };

export default function KnowledgeQueuePage() {
  return (
    <PermissionGate permission="knowledge.read">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat antrean…" />}
      >
        <QueueContent />
      </Suspense>
    </PermissionGate>
  );
}

async function QueueContent() {
  const { session, units } = await knowledgePageContext();
  return (
    <QueueView variant="queue" roles={session.roles} units={units} />
  );
}
