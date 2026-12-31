"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import {
  AlertCircle,
  ArrowLeft,
  Bot,
  CheckCircle2,
  Clock,
  FileText,
  Send,
  User,
  UserCheck,
} from "lucide-react";
import { ConfirmDialog } from "@/components/confirm-dialog";
import {
  Callout,
  ConversationStatusBadge,
  ModeBadge,
  SkeletonRows,
} from "@/components/admin-status";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import { SkeletonRow } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/lib/ui/toast";
import {
  ADMIN_MESSAGE_MAX_PAGES,
  ADMIN_MESSAGE_PAGE_SIZE,
  adminErrorMessage,
  assignConversationUnit,
  getAdminConversation,
  listAdminAssignees,
  listAdminMessages,
  messageLoadWindow,
  newIdempotencyKey,
  reassignConversation,
  resolveInitialUnitId,
  resolveReplyKey,
  returnConversationToAi,
  sendStaffReply,
  takeoverConversation,
  type AdminConversationDetail,
  type AdminMessage,
  type AdminMessageDelivery,
  type UserRef,
} from "@/lib/api/admin.ts";
import { apiFetch } from "@/lib/api/client.ts";
import {
  formatDateTime,
  parseEducationUnitsPage,
  type EducationUnit,
} from "@/lib/api/conversations.ts";
import { cn } from "@/lib/utils";

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/iu;

function deliveryLabel(
  message: AdminMessage,
): { label: string; tone: "muted" | "success" | "warning" | "danger" } | null {
  if (message.sender_type !== "admin" && message.sender_type !== "agent") return null;
  const delivery: AdminMessageDelivery | null = message.delivery;
  if (!delivery) {
    return message.sender_type === "admin" && message.status === "sent"
      ? { label: "Tersimpan", tone: "success" }
      : null;
  }
  switch (delivery.status) {
    case "queued":
      return { label: "Menunggu antrean", tone: "warning" };
    case "processing":
      return { label: "Mengirim", tone: "warning" };
    case "sent":
      return { label: "Terkirim", tone: "success" };
    case "delivered":
      return { label: "Terkirim ke WhatsApp", tone: "success" };
    case "read":
      return { label: "Dibaca", tone: "success" };
    case "cancelled":
      return { label: "Dibatalkan", tone: "muted" };
    case "failed":
      return { label: `Gagal dikirim${delivery.error_code ? ` · ${delivery.error_code}` : ""}`, tone: "danger" };
  }
}

function DeliveryStatus({ message }: { message: AdminMessage }) {
  const delivery = deliveryLabel(message);
  if (!delivery) return null;
  const Icon =
    delivery.tone === "success"
      ? CheckCircle2
      : delivery.tone === "danger"
        ? AlertCircle
        : Clock;
  return (
    <span
      className={cn(
        "mt-1 flex items-center gap-1 text-[11px]",
        delivery.tone === "success"
          ? "text-success"
          : delivery.tone === "danger"
            ? "text-destructive"
            : "text-muted-foreground",
      )}
    >
      <Icon className="size-3" aria-hidden />
      {delivery.label}
    </span>
  );
}

function EvidenceList({ message }: { message: AdminMessage }) {
  const evidence = message.metadata.evidence;
  if (!Array.isArray(evidence)) return null;
  const titles = evidence
    .filter((item): item is Record<string, unknown> => typeof item === "object" && item !== null)
    .map((item) => (typeof item.document_title === "string" ? item.document_title : null))
    .filter((item): item is string => Boolean(item));
  if (titles.length === 0) return null;
  return (
    <ul className="mt-1.5 space-y-0.5 border-t border-current/10 pt-1.5 text-[11px] text-muted-foreground">
      {titles.map((title, index) => (
        <li key={`${title}-${index}`} className="flex items-center gap-1">
          <FileText className="size-3" aria-hidden />
          {title}
        </li>
      ))}
    </ul>
  );
}

function MessageRow({
  message,
  currentUserId,
}: {
  message: AdminMessage;
  currentUserId: string;
}) {
  if (message.direction === "internal") return null;
  const isContact = message.sender_type === "contact";
  const isAdmin = message.sender_type === "admin";
  const isAgent = message.sender_type === "agent";
  if (!isContact && !isAdmin && !isAgent) return null;

  return (
    <article
      className={cn("flex flex-col", isContact ? "items-start" : "items-end")}
      aria-label={isContact ? "Pesan pelanggan" : isAdmin ? "Pesan staf" : "Pesan asisten AI"}
    >
      <div
        className={cn(
          "max-w-[88%] rounded-xl px-3.5 py-2.5 text-sm",
          isContact
            ? "bg-muted text-foreground"
            : isAdmin
              ? "border border-primary/30 bg-primary/5 text-card-foreground"
              : "border border-info/30 bg-info/10 text-card-foreground",
        )}
      >
        {message.content}
        <EvidenceList message={message} />
      </div>
      <div
        className={cn(
          "mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground",
          isContact ? "" : "justify-end",
        )}
      >
        {isContact ? (
          <><User className="size-3" aria-hidden /> Pelanggan</>
        ) : isAdmin ? (
          <><UserCheck className="size-3" aria-hidden /> Staf · {message.sender_user?.id === currentUserId ? "Anda" : message.sender_user?.display_name ?? "Staf"}</>
        ) : (
          <><Bot className="size-3" aria-hidden /> AI</>
        )}
        <span>· {formatDateTime(message.created_at)}</span>
      </div>
      <DeliveryStatus message={message} />
    </article>
  );
}

type PendingAction = "takeover" | "reassign" | "return" | "unit" | "reply" | null;

export function AdminConversationDetailView({
  id,
  currentUserId,
  canTakeover,
  canReassign,
  canReturn,
  canReply,
  canAssignUnit,
}: {
  id: string;
  currentUserId: string;
  canTakeover: boolean;
  canReassign: boolean;
  canReturn: boolean;
  canReply: boolean;
  canAssignUnit: boolean;
}) {
  const [detail, setDetail] = useState<AdminConversationDetail | null>(null);
  const [messages, setMessages] = useState<AdminMessage[]>([]);
  const [messagesError, setMessagesError] = useState<string | null>(null);
  const [messagesTruncated, setMessagesTruncated] = useState<{ shown: number; total: number } | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  const [pending, setPending] = useState<PendingAction>(null);
  const [successAction, setSuccessAction] = useState<PendingAction>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [replyText, setReplyText] = useState("");
  const [replyError, setReplyError] = useState<string | null>(null);
  const [replyKeyState, setReplyKeyState] = useState<{ key: string; text: string } | null>(null);

  const [reassignOpen, setReassignOpen] = useState(false);
  const [reassignUsers, setReassignUsers] = useState<UserRef[]>([]);
  const [reassignSelected, setReassignSelected] = useState("");
  const [reassignLoading, setReassignLoading] = useState(false);
  const [reassignError, setReassignError] = useState<string | null>(null);
  const [reassignSubmitError, setReassignSubmitError] = useState<string | null>(null);
  const [returnOpen, setReturnOpen] = useState(false);
  const [returnSubmitError, setReturnSubmitError] = useState<string | null>(null);
  const [unitOpen, setUnitOpen] = useState(false);
  const [unitId, setUnitId] = useState("");
  const [unitSubmitError, setUnitSubmitError] = useState<string | null>(null);
  const [units, setUnits] = useState<EducationUnit[]>([]);
  const [unitsLoading, setUnitsLoading] = useState(false);
  const [unitsError, setUnitsError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      setActionError(null);
      setMessagesError(null);
      setMessagesTruncated(null);
      try {
        const nextDetail = await getAdminConversation(id);
        if (!active) return;
        setDetail(nextDetail);
        try {
          const first = await listAdminMessages(id, {
            limit: ADMIN_MESSAGE_PAGE_SIZE,
            offset: 0,
          });
          if (!active) return;
          const total = Math.max(first.pagination.total, first.items.length);
          const window = messageLoadWindow(total);
          const all: AdminMessage[] = [];
          let offset = 0;

          if (!window.truncated) {
            all.push(...first.items);
            offset = first.items.length;
            setMessages([...all]);
            for (
              let page = 1;
              page < ADMIN_MESSAGE_MAX_PAGES && offset < total;
              page += 1
            ) {
              const result = await listAdminMessages(id, {
                limit: ADMIN_MESSAGE_PAGE_SIZE,
                offset,
              });
              if (!active) return;
              all.push(...result.items);
              offset += result.items.length;
              setMessages([...all]);
              if (result.items.length < ADMIN_MESSAGE_PAGE_SIZE) break;
            }
          } else {
            offset = window.start;
            for (
              let page = 0;
              page < ADMIN_MESSAGE_MAX_PAGES && offset < total;
              page += 1
            ) {
              const result = await listAdminMessages(id, {
                limit: ADMIN_MESSAGE_PAGE_SIZE,
                offset,
              });
              if (!active) return;
              all.push(...result.items);
              offset += result.items.length;
              setMessages([...all]);
              setMessagesTruncated({ shown: all.length, total });
              if (result.items.length < ADMIN_MESSAGE_PAGE_SIZE) break;
            }
          }
        } catch (caught) {
          if (active) setMessagesError(adminErrorMessage(caught));
        }
      } catch (caught) {
        if (active) setError(adminErrorMessage(caught));
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [id, reload]);

  const unitName =
    detail?.unit_state === "unresolved"
      ? "Unit belum terdeteksi"
      : units.find((entry) => entry.id === detail?.education_unit_id)?.name ??
        detail?.education_unit_id ??
        "Unit tidak tersedia";

  useEffect(() => {
    if (!detail || units.length > 0) return;
    let active = true;
    apiFetch<unknown>("/education-units?status=active&limit=100&offset=0")
      .then((body) => {
        if (active) setUnits(parseEducationUnitsPage(body).units);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [detail, units.length]);

  async function runAction(
    kind: Exclude<PendingAction, "reply" | null>,
    action: () => Promise<string | null>,
    onError?: (message: string) => void,
  ) {
    setPending(kind);
    setActionError(null);
    setNotice(null);
    try {
      const message = await action();
      setSuccessAction(kind);
      const successMessage = message ?? "Aksi berhasil.";
      toast.success(successMessage);
      setReload((value) => value + 1);
      if (message) setNotice(message);
      await new Promise((resolve) => window.setTimeout(resolve, 600));
      setSuccessAction(null);
      setReassignOpen(false);
      setReturnOpen(false);
      setUnitOpen(false);
    } catch (caught) {
      const message = adminErrorMessage(caught);
      toast.error(message);
      if (onError) onError(message);
      else setActionError(message);
    } finally {
      setPending(null);
    }
  }

  async function onTakeover() {
    if (!detail) return;
    await runAction("takeover", async () => {
      const result = await takeoverConversation(
        id,
        { expected_handling_revision: detail.handling_revision },
        newIdempotencyKey(),
      );
      return result.data.changed
        ? "Takeover berhasil. Mode manusia aktif dan AI dijeda."
        : "Anda sudah menangani percakapan ini.";
    });
  }

  async function loadReassignUsers() {
    setReassignLoading(true);
    setReassignError(null);
    try {
      const users = await listAdminAssignees(id);
      setReassignUsers(users);
      setReassignSelected((current) =>
        users.some((entry) => entry.id === current) ? current : "",
      );
    } catch (caught) {
      setReassignUsers([]);
      setReassignError(adminErrorMessage(caught));
    } finally {
      setReassignLoading(false);
    }
  }

  function openReassignDialog() {
    setReassignOpen(true);
    setReassignUsers([]);
    setReassignSelected("");
    setReassignError(null);
    setReassignSubmitError(null);
    void loadReassignUsers();
  }

  async function onReassign() {
    if (!detail) return;
    if (!reassignSelected) {
      setReassignSubmitError("Pilih staf tujuan terlebih dahulu.");
      return;
    }
    setReassignSubmitError(null);
    await runAction(
      "reassign",
      async () => {
        await reassignConversation(
          id,
          { expected_handling_revision: detail.handling_revision, assignee_user_id: reassignSelected },
          newIdempotencyKey(),
        );
        setReassignSelected("");
        setReassignSubmitError(null);
        return "Reassign berhasil. Assignee diperbarui dan dicatat di audit.";
      },
      setReassignSubmitError,
    );
  }

  function openReturnDialog() {
    setReturnSubmitError(null);
    setReturnOpen(true);
  }

  async function onReturnToAi() {
    if (!detail) return;
    setReturnSubmitError(null);
    await runAction(
      "return",
      async () => {
        await returnConversationToAi(
          id,
          { expected_handling_revision: detail.handling_revision },
          newIdempotencyKey(),
        );
        return "Percakapan dikembalikan ke AI. Pesan lama tidak dijawab otomatis.";
      },
      setReturnSubmitError,
    );
  }

  async function openUnitDialog() {
    setUnitOpen(true);
    setUnitsError(null);
    setUnitSubmitError(null);
    if (units.length > 0) {
      setUnitId((current) => resolveInitialUnitId(units, current));
      return;
    }
    setUnitsLoading(true);
    try {
      const body = await apiFetch<unknown>("/education-units?status=active&limit=100&offset=0");
      const parsed = parseEducationUnitsPage(body).units;
      setUnits(parsed);
      setUnitId((current) => resolveInitialUnitId(parsed, current));
    } catch (caught) {
      setUnitsError(adminErrorMessage(caught));
    } finally {
      setUnitsLoading(false);
    }
  }

  async function onAssignUnit() {
    if (!detail) return;
    if (!UUID_PATTERN.test(unitId)) {
      setUnitSubmitError("Pilih unit pendidikan yang valid.");
      return;
    }
    setUnitSubmitError(null);
    await runAction(
      "unit",
      async () => {
        await assignConversationUnit(
          id,
          { expected_handling_revision: detail.handling_revision, education_unit_id: unitId },
          newIdempotencyKey(),
        );
        return "Unit percakapan berhasil ditetapkan.";
      },
      setUnitSubmitError,
    );
  }

  async function onSendReply() {
    if (!detail) return;
    const text = replyText.trim();
    if (!text) return;
    const nextKeyState = resolveReplyKey(replyKeyState, text);
    if (nextKeyState !== replyKeyState) setReplyKeyState(nextKeyState);
    const key = nextKeyState.key;
    setPending("reply");
    setReplyError(null);
    setActionError(null);
    setNotice(null);
    try {
      const result = await sendStaffReply(id, { message: text }, key);
      setMessages((current) =>
        current.some((message) => message.id === result.data.id)
          ? current
          : [...current, result.data],
      );
      setReplyText("");
      setReplyKeyState(null);
      setSuccessAction("reply");
      toast.success(
        result.replayed
          ? "Balasan sebelumnya sudah tersimpan."
          : "Balasan staf berhasil dikirim.",
      );
      window.setTimeout(() => setSuccessAction(null), 900);
      setNotice(
        result.replayed
          ? "Balasan sebelumnya sudah tersimpan (idempotency replay)."
          : result.data.delivery
            ? "Balasan masuk antrean pengiriman WhatsApp."
            : "Balasan staf tersimpan di riwayat percakapan.",
      );
      setReload((value) => value + 1);
    } catch (caught) {
      const message = adminErrorMessage(caught);
      setReplyError(message);
      toast.error(message);
    } finally {
      setPending(null);
    }
  }

  if (loading) {
    return (
      <div className="space-y-4">
        <BackLink />
        <SkeletonRows rows={4} />
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="space-y-4">
        <BackLink />
        <Callout
          tone="danger"
          action={
            <Button variant="outline" className="h-11" onClick={() => setReload((value) => value + 1)}>
              Coba lagi
            </Button>
          }
        >
          {error ?? "Percakapan tidak dapat dimuat."}
        </Callout>
      </div>
    );
  }

  const isHuman = detail.handling_mode === "human";
  const canTakeoverNow = canTakeover && (!isHuman || !detail.assigned_user_id);

  return (
    <div className="space-y-4">
      <BackLink />

      <Card>
        <CardContent className="space-y-4 p-4 sm:p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-xl font-semibold tracking-tight sm:text-2xl">
                  {detail.title}
                </h1>
                <ConversationStatusBadge status={detail.status} />
                <ModeBadge mode={detail.handling_mode} />
              </div>
              <p className="mt-1 text-xs text-muted-foreground">
                {detail.channel.type === "whatsapp" ? "WhatsApp" : "Web"} ·{" "}
                {unitName} · Aktivitas terakhir{" "}
                {formatDateTime(detail.last_message_at ?? detail.created_at)}
              </p>
            </div>
            <Button variant="outline" className="h-11" onClick={() => setReload((value) => value + 1)}>
              Muat ulang
            </Button>
          </div>

          <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/30 p-3">
            <ModeBadge mode={detail.handling_mode} />
            <span className="text-sm text-muted-foreground">
              {detail.assignee
                ? `Assignee: ${detail.assignee.display_name}`
                : "Belum ditugaskan"}
            </span>
            <div className="ml-auto flex flex-wrap gap-2">
              {canTakeoverNow ? (
                <Button className="h-11" onClick={() => void onTakeover()} disabled={pending !== null} loading={pending === "takeover"} success={successAction === "takeover"} loadingText="Mengambil alih..." successText="Berhasil">
                  <UserCheck aria-hidden />
                  Ambil alih
                </Button>
              ) : null}
              {isHuman && canReassign ? (
                <Button variant="outline" className="h-11" onClick={openReassignDialog} disabled={pending !== null}>
                  Reassign
                </Button>
              ) : null}
              {isHuman && canReturn ? (
                <Button variant="outline" className="h-11" onClick={openReturnDialog} disabled={pending !== null}>
                  Kembalikan ke AI
                </Button>
              ) : null}
              {detail.unit_state === "unresolved" && canAssignUnit ? (
                <Button variant="outline" className="h-11" onClick={() => void openUnitDialog()} disabled={pending !== null}>
                  Tetapkan unit
                </Button>
              ) : null}
            </div>
          </div>

          {detail.unit_state === "unresolved" ? (
            <Callout tone="warning">
              Unit belum terdeteksi. Percakapan WAHA ini terlihat untuk cakupan
              all_units/system; tetapkan unit agar staf unit dapat mengoperasikannya.
            </Callout>
          ) : null}

          {notice ? <Callout tone="success">{notice}</Callout> : null}
          {actionError ? <Callout tone="danger">{actionError}</Callout> : null}
          {!isHuman ? (
            <Callout tone="info">
              AI aktif — staf dapat mengambil alih. Selama mode AI, balasan otomatis
              berjalan; ambil alih untuk menghentikan balasan AI yang belum terkirim.
            </Callout>
          ) : (
            <Callout tone="warning">
              AI dijeda — mode manusia aktif. Pesan masuk tetap disimpan, tetapi
              tidak memicu balasan AI. Hanya pesan baru setelah dikembalikan ke AI
              yang diproses AI.
            </Callout>
          )}
        </CardContent>
      </Card>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <Card className="flex min-h-[28rem] min-w-0 flex-col">
          <div className="border-b px-4 py-3 text-sm font-semibold">Riwayat pesan</div>
          <div
            role="log"
            aria-live="polite"
            aria-label="Riwayat pesan percakapan"
            className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4"
          >
            {messagesTruncated ? (
              <p role="status" className="rounded-lg border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                Menampilkan {messagesTruncated.shown} pesan terbaru dari {messagesTruncated.total} pesan; pesan lebih lama tidak dimuat.
              </p>
            ) : null}
            {messages.length === 0 ? (
              <EmptyState
                title="Belum ada pesan"
                description="Riwayat pesan percakapan ini masih kosong."
              />
            ) : (
              messages.map((message) => (
                <MessageRow key={message.id} message={message} currentUserId={currentUserId} />
              ))
            )}
          </div>

          {messagesError ? (
            <div className="border-t p-3">
              <Callout tone="warning">Sebagian data gagal dimuat: {messagesError}</Callout>
            </div>
          ) : null}

          <div className="border-t p-3">
            {isHuman ? (
              canReply ? (
                <form
                  className="space-y-2"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void onSendReply();
                  }}
                >
                  <label htmlFor="staff-reply" className="sr-only">
                    Tulis balasan sebagai staf
                  </label>
                  <Textarea
                    id="staff-reply"
                    value={replyText}
                    onChange={(event) => {
                      const next = event.target.value;
                      setReplyText(next);
                      if (next.trim() !== replyKeyState?.text) setReplyKeyState(null);
                      setReplyError(null);
                    }}
                    onKeyDown={(event) => {
                      if (event.key === "Enter" && !event.shiftKey) {
                        event.preventDefault();
                        void onSendReply();
                      }
                    }}
                    rows={2}
                    placeholder="Tulis balasan sebagai staf..."
                    disabled={pending === "reply"}
                    className="min-h-11 resize-y"
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-[11px] text-muted-foreground">
                      {detail.channel.type === "whatsapp"
                        ? "Balasan tampil sebagai admin dan dikirim lewat WhatsApp."
                        : "Balasan staf tersimpan di riwayat; tidak ada pengiriman WAHA."}
                    </p>
                    <Button
                      type="submit"
                      className="h-11"
                      disabled={!replyText.trim()}
                      loading={pending === "reply"}
                      success={successAction === "reply"}
                      loadingText="Mengirim..."
                      successText="Terkirim"
                    >
                      <Send aria-hidden />
                      Kirim balasan
                    </Button>
                  </div>
                  {replyError ? (
                    <Callout
                      tone="danger"
                      action={
                        replyText.trim() ? (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-11"
                            onClick={() => void onSendReply()}
                            disabled={pending !== null}
                            loading={pending === "reply"}
                            loadingText="Mengirim..."
                          >
                            Kirim ulang
                          </Button>
                        ) : undefined
                      }
                    >
                      {replyError}
                    </Callout>
                  ) : null}
                </form>
              ) : (
                <p className="text-sm text-muted-foreground">
                  Anda tidak memiliki izin membalas percakapan ini.
                </p>
              )
            ) : (
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <p className="text-sm font-medium">Ambil alih untuk membalas sebagai staf</p>
                  <p className="text-xs text-muted-foreground">
                    Balasan staf hanya tersedia saat mode manusia. Mode AI aktif berhenti setelah takeover efektif.
                  </p>
                </div>
                {canTakeover ? (
                  <Button className="h-11" onClick={() => void onTakeover()} disabled={pending !== null} loading={pending === "takeover"} success={successAction === "takeover"} loadingText="Mengambil alih..." successText="Berhasil">
                    <UserCheck aria-hidden />
                    Ambil alih
                  </Button>
                ) : null}
              </div>
            )}
          </div>
        </Card>

        <Card className="h-fit">
          <CardContent className="space-y-4 p-4">
            <div>
              <p className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">
                Penanganan
              </p>
              <div className="mt-2">
                <ModeBadge mode={detail.handling_mode} />
              </div>
            </div>
            <div className="space-y-2 border-t pt-3 text-sm">
              <InfoRow label="Assignee" value={detail.assignee?.display_name ?? "Belum ditugaskan"} />
              <InfoRow label="Kanal" value={detail.channel.type === "whatsapp" ? "WhatsApp" : "Web"} />
              <InfoRow label="Unit" value={unitName} />
              <InfoRow label="Owner" value={detail.owner?.display_name ?? "—"} />
              <InfoRow label="Dibuat" value={formatDateTime(detail.created_at)} />
              <InfoRow label="Aktivitas terakhir" value={formatDateTime(detail.last_message_at ?? detail.created_at)} />
            </div>
            <div className="border-t pt-3 text-xs leading-relaxed text-muted-foreground">
              Pesan yang masuk selama AI dijeda tidak dijawab otomatis saat
              dikembalikan ke AI. Hanya pesan baru setelah mode AI yang diproses AI.
              Perubahan mode dan assignee tercatat di log audit.
            </div>
          </CardContent>
        </Card>
      </div>

      <ConfirmDialog
        open={reassignOpen}
        title="Reassign percakapan"
        description="Pilih staf aktif yang memiliki cakupan unit dan izin membalas. Assignee bukan kunci eksklusif balasan."
        confirmLabel="Reassign"
        pending={pending === "reassign"}
        success={successAction === "reassign"}
        confirmDisabled={
          reassignLoading ||
          Boolean(reassignError) ||
          reassignUsers.length === 0 ||
          !reassignSelected
        }
        onConfirm={() => void onReassign()}
        onClose={() => {
          if (pending !== "reassign") {
            setReassignOpen(false);
            setReassignSubmitError(null);
          }
        }}
      >
        {reassignLoading ? (
          <div role="status" aria-busy="true" className="space-y-2"><span className="sr-only">Memuat staf eligible…</span><SkeletonRow compact /><SkeletonRow compact /></div>
        ) : reassignError ? (
          <Callout
            tone="danger"
            action={
              <Button
                variant="outline"
                size="sm"
                className="h-11"
                onClick={() => void loadReassignUsers()}
                disabled={pending !== null}
              >
                Coba lagi
              </Button>
            }
          >
            {reassignError}
          </Callout>
        ) : reassignUsers.length === 0 ? (
          <Callout
            tone="warning"
            action={
              <Button
                variant="outline"
                size="sm"
                className="h-11"
                onClick={() => void loadReassignUsers()}
                disabled={pending !== null}
              >
                Muat ulang
              </Button>
            }
          >
            Tidak ada staf eligible untuk percakapan ini.
          </Callout>
        ) : (
          <fieldset className="space-y-2">
            <legend className="text-sm font-medium">Pilih staf tujuan</legend>
            <div className="space-y-2">
              {reassignUsers.map((user) => (
                <label
                  key={user.id}
                  className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border px-3 py-2 text-sm focus-within:ring-2 focus-within:ring-ring has-[:checked]:border-primary has-[:checked]:bg-primary/5"
                >
                  <input
                    type="radio"
                    name="reassign-assignee"
                    value={user.id}
                    checked={reassignSelected === user.id}
                    onChange={() => {
                      setReassignSelected(user.id);
                      setReassignSubmitError(null);
                    }}
                    disabled={pending === "reassign"}
                    className="size-4 shrink-0 accent-[var(--primary)]"
                  />
                  <span className="min-w-0">
                    {user.display_name}
                    {user.id === detail.assigned_user_id ? (
                      <span className="ml-1 text-xs text-muted-foreground">(saat ini)</span>
                    ) : null}
                  </span>
                </label>
              ))}
            </div>
          </fieldset>
        )}
        {reassignSubmitError ? (
          <Callout tone="danger">{reassignSubmitError}</Callout>
        ) : null}
      </ConfirmDialog>

      <ConfirmDialog
        open={returnOpen}
        title="Kembalikan ke AI?"
        description="Mode manusia berakhir dan assignee dikosongkan. Pesan lama tidak dijawab otomatis; hanya pesan baru setelah mode AI yang diproses AI."
        confirmLabel="Kembalikan ke AI"
        pending={pending === "return"}
        success={successAction === "return"}
        onConfirm={() => void onReturnToAi()}
        onClose={() => {
          if (pending !== "return") {
            setReturnOpen(false);
            setReturnSubmitError(null);
          }
        }}
      >
        {returnSubmitError ? <Callout tone="danger">{returnSubmitError}</Callout> : null}
      </ConfirmDialog>

      <ConfirmDialog
        open={unitOpen}
        title="Tetapkan unit percakapan"
        description="Hanya untuk percakapan yang unitnya belum terdeteksi. Setelah ditetapkan, staf unit tersebut dapat melihat dan menangani percakapan."
        confirmLabel="Tetapkan unit"
        pending={pending === "unit"}
        success={successAction === "unit"}
        confirmDisabled={unitsLoading || Boolean(unitsError) || units.length === 0 || !UUID_PATTERN.test(unitId)}
        onConfirm={() => void onAssignUnit()}
        onClose={() => {
          if (pending !== "unit") {
            setUnitOpen(false);
            setUnitSubmitError(null);
          }
        }}
      >
        {unitsLoading ? (
          <div role="status" aria-busy="true" className="space-y-2"><span className="sr-only">Memuat unit…</span><SkeletonRow compact /><SkeletonRow compact /></div>
        ) : unitsError ? (
          <Callout tone="danger">{unitsError}</Callout>
        ) : (
          <label htmlFor="assign-unit-id" className="block space-y-1.5 text-sm font-medium">
            <span>Unit pendidikan</span>
            <select
              id="assign-unit-id"
              value={unitId}
              onChange={(event) => {
                setUnitId(event.target.value);
                setUnitSubmitError(null);
              }}
              disabled={pending === "unit"}
              className="flex h-11 w-full rounded-md border border-input bg-card px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              {units.map((entry) => (
                <option key={entry.id} value={entry.id}>
                  {entry.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {unitSubmitError ? <Callout tone="danger">{unitSubmitError}</Callout> : null}
      </ConfirmDialog>
    </div>
  );
}

function InfoRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-start justify-between gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="text-right font-medium">{value}</span>
    </div>
  );
}

function BackLink() {
  return (
    <Link
      href="/admin/conversations"
      className={cn(buttonVariants({ variant: "ghost", size: "sm" }), "h-11")}
    >
      <ArrowLeft aria-hidden />
      Kembali ke Kotak Masuk
    </Link>
  );
}
