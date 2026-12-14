import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { QueueView } from "@/features/knowledge/queue-view";
import { knowledgePageContext } from "../context";

export const metadata: Metadata = { title: "Tinjauan Pengetahuan" };

export default function KnowledgeReviewPage() {
  return (
    <PermissionGate permission="knowledge.review">
      <Suspense
        fallback={<div className="h-96 animate-pulse rounded-xl border bg-card" />}
      >
        <ReviewQueue />
      </Suspense>
    </PermissionGate>
  );
}

async function ReviewQueue() {
  const { session, units } = await knowledgePageContext();
  return (
    <QueueView
      variant="review"
      permissions={session.permissions}
      units={units}
    />
  );
}
