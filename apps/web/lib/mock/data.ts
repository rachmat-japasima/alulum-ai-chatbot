import type { AlulumMessage } from "@/lib/chat/types";

/**
 * Temporary UI fixtures. Only imported by dashboard screens that render a
 * visible "data contoh" notice; never used as a production data source.
 */
export type MockConversation = {
  id: string;
  contactName: string;
  phoneMasked: string;
  unit: string;
  channel: "WhatsApp";
  status: "Aktif" | "Selesai" | "Menunggu klarifikasi";
  lastMessage: string;
  updatedAt: string;
};

export const demoConversations: MockConversation[] = [
  {
    id: "demo-1",
    contactName: "Ibu Sari",
    phoneMasked: "+62 812-****-4321",
    unit: "SMP",
    channel: "WhatsApp",
    status: "Aktif",
    lastMessage: "Berapa biaya pendaftaran PPDB tahun ini?",
    updatedAt: "2026-12-03T02:15:00.000Z",
  },
  {
    id: "demo-2",
    contactName: "Bapak Hadi",
    phoneMasked: "+62 813-****-9087",
    unit: "SMA",
    channel: "WhatsApp",
    status: "Menunggu klarifikasi",
    lastMessage: "Jadwal ujian semester ganjil untuk kelas XII?",
    updatedAt: "2026-12-02T09:40:00.000Z",
  },
  {
    id: "demo-3",
    contactName: "Ibu Nur",
    phoneMasked: "+62 856-****-1122",
    unit: "RA",
    channel: "WhatsApp",
    status: "Selesai",
    lastMessage: "Terima kasih atas informasinya.",
    updatedAt: "2026-12-01T04:05:00.000Z",
  },
];

export function getDemoConversation(id: string): MockConversation | undefined {
  return demoConversations.find((conversation) => conversation.id === id);
}

export function getDemoMessages(id: string): AlulumMessage[] {
  if (id !== "demo-1") return [];

  return [
    {
      id: "demo-m1",
      role: "user",
      parts: [{ type: "text", text: "Berapa biaya pendaftaran PPDB tahun ini?" }],
    },
    {
      id: "demo-m2",
      role: "assistant",
      parts: [
        {
          type: "data-activity",
          data: {
            label: "Mencari pengetahuan yang sudah dipublikasikan",
            state: "done",
          },
        },
        {
          type: "text",
          text: "Biaya pendaftaran PPDB 2026/2027 untuk jenjang SMP adalah Rp150.000, dibayarkan saat pengambilan formulir. Rincian biaya lain mengikuti panduan resmi yang dilampirkan.",
        },
        {
          type: "source-document",
          sourceId: "demo-doc-1",
          mediaType: "application/pdf",
          title: "Panduan PPDB 2026/2027 — SMP",
        },
      ],
    },
    {
      id: "demo-m3",
      role: "user",
      parts: [{ type: "text", text: "Apakah bisa daftar secara online?" }],
    },
    {
      id: "demo-m4",
      role: "assistant",
      parts: [
        {
          type: "text",
          text: "Pendaftaran online dibuka mulai 5 Januari 2027 melalui formulir resmi. Pastikan berkas yang diunggah sudah lengkap sebelum mengirim.",
        },
        {
          type: "source-url",
          sourceId: "demo-src-1",
          url: "https://alulum.example/ppdb",
          title: "Halaman resmi PPDB",
        },
      ],
    },
  ];
}

export function formatDemoTime(iso: string): string {
  return new Intl.DateTimeFormat("id-ID", {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone: "Asia/Jakarta",
  }).format(new Date(iso));
}
