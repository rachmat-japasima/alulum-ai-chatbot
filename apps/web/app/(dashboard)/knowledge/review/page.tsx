import { Suspense } from "react";
import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { QueueView } from "@/features/knowledge/queue-view";
import { knowledgePageContext } from "../context";
import { SkeletonDetailPage } from "@/components/ui/skeleton";

export const metadata: Metadata = { title: "Tinjauan Pengetahuan" };

export default function KnowledgeReviewPage() {
  return (
    <PermissionGate permission="knowledge.review">
      <Suspense
        fallback={<SkeletonDetailPage label="Memuat tinjauan…" />}
      >
        <ReviewQueue />
      </Suspense>
    </PermissionGate>
  );
}

async function ReviewQueue() {
  const { session, units } = await knowledgePageContext();
  return (
    <QueueView variant="review" roles={session.roles} units={units} />
  );
}
