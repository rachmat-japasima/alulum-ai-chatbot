# 15 — Dashboard and Frontend Specification

## 1. Frontend principles

- Next.js App Router + TypeScript.
- Vercel AI SDK UI for chat interaction, streaming, and interactive message parts.
- Frontend talks to Go API only.
- Server-side authorization is authoritative; UI visibility is only a usability feature.
- Design responsive layouts for desktop-first administration and mobile access.
- Use accessible forms, keyboard navigation, clear loading/error/empty states.

## 2. Navigation structure

Suggested primary navigation:

1. Overview
2. Conversations
3. Knowledge Base
4. Education Units
5. Contacts & Fallback
6. Users & Access
7. AI & Integrations
8. System Activity

Only show navigation items permitted for the signed-in user.

## 3. Overview

Show:
- WhatsApp connection status.
- API, agent runtime, database, and queue health.
- Recent conversations.
- Message volume and delivery status.
- Knowledge ingestion jobs requiring attention.
- AI usage and estimated cost where provider data is available.
- Recent audit/security events for authorized administrators.

Avoid presenting unverified or estimated figures as exact values. Hitungan job knowledge yang memerlukan perhatian diambil dari `GET /api/v1/knowledge/documents?job_attention=true&limit=1` (`meta.pagination.total`) dan menautkan ke antrean knowledge terfilter `attention`.

## 4. Conversations

List view:
- Contact display name/phone with privacy-aware formatting.
- Last message and timestamp.
- Channel.
- Conversation status.
- Detected education unit.
- Assigned department (if used).
- Active agent and execution status.

Detail view:
- Chronological message history.
- Delivery status.
- Source references used for answers.
- Safe agent activity timeline.
- Conversation metadata and clarification state.
- Admin notes, takeover/handover state, assignment, staff reply, dan return-to-AI sesuai scope MVP yang disetujui (D-03; lihat implementasi admin).

Do not display private model reasoning.

## 5. Knowledge Base

### 5.1 Upload

- Format v1 hanya TXT, MD, CSV, DOCX. PDF ditolak dengan copy bahwa PDF ditunda ke perubahan terpisah. Tidak ada unggahan gambar, XLSX, OCR, atau structured-table extraction.
- Batas berkas terlihat pengguna **25,000,000 byte**; envelope multipart 27,000,000 byte adalah overhead transport dan tidak menambah izin ukuran berkas. Batas diambil dari `GET /api/v1/knowledge/intake-policy` dan backend tetap otoritatif.
- Field unggahan dokumen: file, judul, unit pendidikan, kategori, bahasa (default `id`), tahun ajaran, berlaku mulai/waktu, berlaku sampai, dan `version_notes` opsional ("Catatan versi", maksimal 2,000 code point, di-trim, kosong menjadi null; advisory untuk reviewer, tidak dipakai jawaban AI).
- Status awal yang terlihat segera setelah 201 dan selama processing adalah **`Diproses`**.
- Unggahan memakai `Idempotency-Key` dan `Knowledge-Upload-Attempt` (1..3). UI tidak mengirim ulang otomatis setelah timeout/network/408/5xx ambigu.
- Copy ambiguitas eksak: batas waktu unggahan **120 detik**; tampilan pemeriksaan menyatakan **"Koneksi terputus setelah 120 detik. Hasil di server belum pasti."** dan batas waktu **120 detik**. Copy 60 detik tidak boleh ada.
- Lookup-before-retry: pada hasil ambigu UI masuk status checking, menonaktifkan retry, dan memanggil `GET /api/v1/knowledge/intake-requests/{idempotency_key}` dengan operation scope yang sama. Retry dengan key yang sama hanya aktif setelah lookup mengembalikan `found=false`; maksimal tiga attempt total. `found=true, completed` langsung menuju dokumen; `found=true, in_progress` tetap polling; setelah tiga attempt tanpa konfirmasi tampil pesan bantuan administrator dan key tidak dipakai lagi.

### 5.2 Library, antrean, dan job attention

- Library/list membaca `document.status` untuk state library/retrieval dan `latest_version.status` untuk state workflow; keduanya tidak disimpulkan satu dari yang lain. Dokumen published dengan versi kerja pending/failed/processing menampilkan badge published sekaligus badge/masalah versi kerja.
- Antrean wajib mencakup **Diproses** (`latest_version_status=processing`), **Menunggu tinjauan** (`pending_review`), **Gagal** (`failed`), dan **Perlu perhatian** (`job_attention=true`).
- `job_attention` true bila job terbaru `failed`, `queued` lebih tua dari 10 menit, atau `leased` dengan lease kedaluwarsa. Detail/list menampilkan state job, attempts/max_attempts, error code aman, umur, dan flag attention. Healthy processing tidak dianggap gagal.
- Filter `Perlu koreksi` hanya tampil untuk versi dengan `latest_version_status=pending_review` dan `latest_review_decision=changes_requested`. Label ini tidak boleh disimpulkan dari status dokumen/versi saja; `pending_review` dengan keputusan null berarti belum direview.

### 5.3 Document detail

Detail dokumen menampilkan field lengkap dari `KnowledgeDocumentDetail`:

- Identitas dan metadata: judul, kategori, unit pendidikan, bahasa, tahun ajaran, validity window, pembuat, timestamp dibuat/diubah.
- State: `status`, `latest_version_status`, `has_published_version`, `version_count`, `latest_review_decision`, `latest_review`, `latest_extraction_metadata` (extractor, hash, counts, warnings, manual edit/reason), dan archive provenance (`archived_at`, `archive_reason`, nested `archive.archived_by`).
- Ringkasan versi terbaru dan published: filename, MIME, ukuran, nomor versi, status, uploader/reviewer/publisher beserta display name dan timestamp, failure code, job terbaru/attention.
- Aksi sesuai permission: unggah versi baru (`knowledge.create`), tinjauan/koreksi extraction (`knowledge.review`), publish dan archive (`knowledge.publish`). Publikasi selalu aksi eksplisit dengan konfirmasi.

### 5.4 Version detail dan Gen6 UI

- Version detail menampilkan field summary lengkap, `content_sha256`, `version_notes` ("Catatan versi"), `extraction_metadata` bertipe, `previous_extraction_sha256`, `last_review`, `reviews`, dan `review_count`.
- Kolom hash versi menampilkan hash pendek bila `content_sha256` non-null dan **em dash (`—`)** bila `content_sha256` null (sebelum extraction atau setelah reprocess membersihkan extraction).
- Extraction preview memakai window code point (default limit 50,000, maksimal 1,000,000); body penuh tidak ditanam di detail. Edit manual membutuhkan `expected_revision`, teks, dan alasan 3..500 karakter; hash sebelumnya/pengganti tercatat di audit.
- Review history ditampilkan berurutan terbaru lebih dulu (`created_at DESC, id DESC`), berisi keputusan, catatan, nama reviewer, dan waktu; daftar dibatasi 100 baris terbaru dan menampilkan total `review_count` (mis. "Menampilkan 100 tinjauan terbaru dari N tinjauan").
- Self-review terlihat dan diizinkan bila pengguna memegang `knowledge.review`: UI menandai "Pengunggah = reviewer" dan tetap mencatat aktor yang sama pada peran uploader dan reviewer.
- `version_notes` ditampilkan di detail/riwayat dan tersedia sebagai field unggahan; nilai tidak pernah masuk extraction atau retrieval.

### 5.5 Source download dan archive

- Tombol unduh sumber memakai endpoint version-addressed, mengunduh bytes sebagai attachment dengan nama dari `Content-Disposition`; response `private, no-store`. Bila objek hilang (`404 SOURCE_OBJECT_NOT_FOUND`) atau storage gagal (`503`), tampilkan error JSON yang aman.
- Berkas sumber tetap dapat diunduh selama alur tinjauan dan setelah arsip oleh principal dengan `knowledge.read`.
- Archive memerlukan `knowledge.publish` dan alasan 3..500 karakter; UI menjelaskan bahwa berkas sumber, extraction, hash, dan riwayat keputusan tetap tersedia. Archive tidak menghapus source object.
- Tidak ada klaim OCR confidence, OCR correction preview, tabel terstruktur, embedding, atau hybrid retrieval di UI v1.

## 6. Access management

Support:
- Multiple role assignments per user.
- Role permissions.
- Scope assignment: system, all units, selected units, or one unit.
- Active/inactive user status.
- Effective-permission preview.
- Audit history for changes.

Important distinction:
- `all_units` scope grants access across education units only for permissions included in the role.
- It does not automatically grant system settings, provider secrets, user administration, or security administration.

## 7. Education units and departments

Education units and departments are separate concepts.

Examples of education units: RA, SD, SMP, SMA.
Examples of departments: PPDB, Academic, Finance, General Administration.

The UI must not use one field to represent both.

## 8. AI and integrations

Display:
- Active LLM provider/model.
- Fallback provider configuration.
- Connection/health status.
- Usage/cost summary where available.
- WAHA connection state and webhook health.
- Storage configuration status (filesystem lokal v1; R2 belum diimplementasikan) tanpa mengekspos credentials.

Secrets are write-only or masked after saving. Never return raw credentials to the browser.

## 9. Chat UI

- Use Vercel AI SDK UI with Go as the custom backend/stream adapter.
- Render assistant text incrementally.
- Render safe status events such as “Searching approved knowledge”.
- Render source references and structured cards only from validated API payloads.
- Support retry and clear failure states.
- Avoid exposing internal prompts, hidden reasoning, or sensitive tool output.
- Keep conversation IDs and server state authoritative.

## 10. UX states

Every major page should define:
- Loading state.
- Empty state.
- Permission denied state.
- Validation error state.
- Network/server error state.
- Partial data state.
- Success confirmation for mutations.

## 11. Accessibility, localization, and CSS tokens

- Primary interface language: Indonesian.
- Prepare copy and date/number formatting for localization.
- Use semantic HTML and accessible labels.
- Do not communicate status by color alone.

Token low-emphasis yang disetujui (Gate 2):

- Light mode: background `#F9FBF9`, muted foreground `#6B756D` — kontras **4.60:1**.
- Dark mode: background `#18231D`, muted foreground `#9AA9A0` — kontras **6.60:1**.
- Guidance eksternal `#8A948C` / 3.13:1 sudah **retired** dan tidak pernah ada sebagai baris repositori; tidak ada klaim bahwa baris repositori dihapus. Implementasi token berada di `apps/web/app/globals.css`.

Bukti desain Gate 2 yang disetujui (paket eksternal non-repo; path lokal di bawah adalah provenance, bukan tautan repositori):

- `/home/rachmat/.orca/bots/pixel/projects/alulum-ai-chatbot/design/knowledge-intake-v1-gen2.figcraft` — SHA-256 `3764831d23a0a0bd0572a99edc5b9d6f6c9fd212be2557b9e3e0e73bd4119f34`.
- `/home/rachmat/.orca/bots/pixel/projects/alulum-ai-chatbot/renders/knowledge-intake-v1-gen2/contrast-checks.json` — SHA-256 `0bf6404b44ceffcd60b7703dbd5f16b76ce7d245832d5b26af56c7f75e83233c`.
- `/home/rachmat/.orca/bots/pixel/projects/alulum-ai-chatbot/renders/knowledge-intake-v1-gen2/approval-validation.json` — SHA-256 `d2d37308dda85a2715f5584157e1ec6ee79799d5819a92f3cd1e0e176c2db2b9`.
- `/home/rachmat/.orca/bots/pixel/projects/alulum-ai-chatbot/renders/knowledge-intake-v1-gen2/Gate2-Report.md` — SHA-256 `533b3a4e900988b757df154a8180f5ae98a772beb63e972fe1d568016b67b309`.
