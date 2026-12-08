import type { Metadata } from "next";
import Link from "next/link";
import { MessagesSquare } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { CreateConversationForm } from "@/features/conversations/create-conversation-form";
import { RefreshButton } from "@/features/conversations/refresh-button";
import {
  conversationActivityAt,
  conversationLoadErrorMessage,
  conversationStatusLabel,
  conversationStatusVariant,
  createScope,
  creatableEducationUnits,
  formatDateTime,
  paginationRange,
  paginationSummary,
  parseConversationPageNumber,
  type ConversationPage,
  type EducationUnit,
} from "@/lib/api/conversations";
import { listConversations, listEducationUnits } from "@/lib/api/server";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { can } from "@/lib/auth/permissions";
import { cn } from "@/lib/utils";

export const metadata: Metadata = { title: "Percakapan" };

const PAGE_SIZE = 20;

export default async function ConversationsPage({
  searchParams,
}: {
  searchParams: Promise<{ page?: string }>;
}) {
  const { page } = await searchParams;
  return (
    <PermissionGate permission="conversations.read">
      <ConversationList page={parseConversationPageNumber(page)} />
    </PermissionGate>
  );
}

async function ConversationList({ page }: { page: number }) {
  const session = await requireApplicationSession();
  const createScopeForSession = createScope(session.roles);
  const canCreate =
    can(session, "education_units.read") && createScopeForSession.allowed;

  let result: ConversationPage | null = null;
  let loadError: string | null = null;
  try {
    result = await listConversations({
      limit: PAGE_SIZE,
      offset: (page - 1) * PAGE_SIZE,
    });
  } catch (error) {
    loadError = conversationLoadErrorMessage(error);
  }

  let units: EducationUnit[] = [];
  let unitsComplete = false;
  if (can(session, "education_units.read")) {
    const unitResult = await listEducationUnits();
    units = unitResult.units;
    unitsComplete = unitResult.complete;
  }
  const unitNames = new Map(units.map((unit) => [unit.id, unit.name]));
  const creatableUnits = canCreate
    ? creatableEducationUnits(session.roles, units)
    : [];

  const range = result ? paginationRange(result.pagination) : null;
  const hasPrevious = page > 1;
  const hasNext = result
    ? result.pagination.offset + result.pagination.limit <
      result.pagination.total
    : false;
  const pastEnd =
    result !== null && page > 1 && result.conversations.length === 0;

  return (
    <div className="space-y-6">
      <PageHeader
        title="Percakapan"
        description="Percakapan web yang Anda buat."
      />

      {canCreate ? (
        <CreateConversationForm
          units={creatableUnits}
          unitsComplete={unitsComplete}
        />
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>Daftar percakapan</CardTitle>
          <CardDescription>
            Urut berdasarkan aktivitas terakhir. Hanya percakapan milik akun
            Anda yang tampil.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          {loadError ? (
            <div
              role="alert"
              className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
            >
              <span>{loadError}</span>
              <RefreshButton />
            </div>
          ) : result === null ? null : result.conversations.length === 0 ? (
            <EmptyState
              icon={<MessagesSquare className="size-8" />}
              title={pastEnd ? "Halaman ini kosong" : "Belum ada percakapan"}
              description={
                pastEnd
                  ? "Tidak ada percakapan pada halaman ini."
                  : "Buat percakapan baru untuk mulai bertanya kepada asisten."
              }
              action={
                pastEnd ? (
                  <Link
                    href="/conversations"
                    className={cn(
                      buttonVariants({ variant: "outline", size: "sm" }),
                      "h-11 min-w-11",
                    )}
                  >
                    Ke halaman pertama
                  </Link>
                ) : undefined
              }
            />
          ) : (
            <ul className="divide-y rounded-lg border">
              {result.conversations.map((conversation) => (
                <li key={conversation.id}>
                  <Link
                    href={`/conversations/${conversation.id}`}
                    className="flex min-h-11 items-start gap-3 px-4 py-4 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <p className="truncate text-sm font-medium">
                          {conversation.title}
                        </p>
                        <Badge
                          variant={conversationStatusVariant(conversation.status)}
                        >
                          {conversationStatusLabel(conversation.status)}
                        </Badge>
                        <span className="ml-auto shrink-0 text-xs text-muted-foreground">
                          {formatDateTime(conversationActivityAt(conversation))}
                        </span>
                      </div>
                      <p className="mt-1 truncate text-xs text-muted-foreground">
                        {unitNames.get(conversation.education_unit_id) ??
                          "Unit tidak tersedia"}{" "}
                        · Dibuat {formatDateTime(conversation.created_at)}
                      </p>
                    </div>
                  </Link>
                </li>
              ))}
            </ul>
          )}

          {result && !loadError ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-xs text-muted-foreground">
                {paginationSummary(
                  range ?? { start: 0, end: 0, total: 0 },
                  pastEnd,
                )}
              </p>
              <div className="flex gap-2">
                {hasPrevious ? (
                  <Link
                    href={`/conversations?page=${page - 1}`}
                    className={cn(
                      buttonVariants({ variant: "outline", size: "sm" }),
                      "h-11 min-w-11",
                    )}
                  >
                    Sebelumnya
                  </Link>
                ) : null}
                {hasNext ? (
                  <Link
                    href={`/conversations?page=${page + 1}`}
                    className={cn(
                      buttonVariants({ variant: "outline", size: "sm" }),
                      "h-11 min-w-11",
                    )}
                  >
                    Berikutnya
                  </Link>
                ) : null}
              </div>
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}
