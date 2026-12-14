# 08 — Data Model (Logical)

Dokumen ini mendefinisikan domain dan entitas logis. Skema knowledge v1 diimplementasikan melalui migration `services/api/migrations/000001_initial_schema.up.sql`, `000012_knowledge_intake.up.sql`, dan `000013_knowledge_version_notes.up.sql`.

## 1. Authentication and authorization

- `users`
- `roles`
- `permissions`
- `role_permissions`
- `user_role_assignments`
- `user_role_assignment_scopes`
- `education_units`
- `departments`

## 2. Channel and conversation

- `channels`
- `webhook_events`
- `contacts`
- `conversations`
- `messages`
- `conversation_events`
- `message_outbox`
- `message_deliveries`

Constraint penting:
- Unique provider message ID per provider/channel bila provider menjaminnya.
- Index conversation ID dan created_at.
- Idempotency key untuk inbound dan outbound.
- Simpan status delivery secara terpisah dari message content.

## 3. Agent execution

- `agents`
- `agent_runs`
- `agent_run_events`
- `agent_tool_calls`
- `agent_provider_usage`

Simpan metadata execution dan referensi ADK session. Jangan menyimpan semua internal reasoning.

`agent_runs` menyimpan `idempotency_key`, `request_fingerprint`, dan `retry_of_run_id`. Key unik per conversation dan tidak memiliki expiry otomatis. Fingerprint SHA-256 membedakan payload identik dari reuse yang berbeda. `retry_of_run_id` hanya merujuk run terminal gagal, batal, atau timeout dalam conversation yang sama.

## 4. Knowledge

Tabel:

- `knowledge_documents`
- `knowledge_document_versions`
- `knowledge_chunks`
- `knowledge_reviews`
- `knowledge_ingestion_jobs`
- `knowledge_intake_requests`
- `knowledge_tables`, `knowledge_table_columns`, `knowledge_table_rows` (skema ada; structured-table extraction bukan perilaku v1)
- `knowledge_sources`

### 4.1 `knowledge_documents`

Kolom utama:

- `id`, `title`, `category`, `education_unit_id`, `status`, `created_by`, `created_at`, `updated_at`.
- `revision` integer `NOT NULL DEFAULT 1 CHECK (revision > 0)`.
- `archived_at`, `archived_by` (FK `users`), `archive_reason` (maks. 500).
- `status` CHECK: `draft`, `processing`, `pending_review`, `approved`, `published`, `rejected`, `failed`, `archived`.

Status dokumen diturunkan dalam transaksi lifecycle yang sama:

```text
archived      bila archived_at IS NOT NULL
published     bila ada versi published dan dokumen tidak archived
selain itu    status versi dengan version_number tertinggi:
              processing, pending_review, approved, rejected, failed, published;
              superseded/archived legacy tanpa published -> draft;
              tanpa versi -> draft
```

Dokumen tanpa versi atau tanpa `education_unit_id` disembunyikan dari koleksi/detail API v1. `status` dokumen tidak dipakai untuk menyimpulkan keputusan review versi terbaru.

### 4.2 `knowledge_document_versions`

Versi memiliki workflow state dan provenance.

- `id`, `document_id`, `version_number` (unik per dokumen).
- `created_by` uuid `NOT NULL REFERENCES users(id) ON DELETE RESTRICT`: pengunggah versi. Jalur create mengisi principal terautentikasi; backfill migration 000012 mengambil `knowledge_documents.created_by` milik dokumen lalu `SET NOT NULL`. Tidak ada default database statis karena uploader adalah fakta aktor.
- `revision` integer `NOT NULL DEFAULT 1 CHECK (revision > 0)`; dinaikkan oleh perubahan lifecycle/extraction/review.
- `status` CHECK: `processing`, `pending_review`, `approved`, `published`, `rejected`, `superseded`, `archived`, `failed`. Default `processing`; status legacy `uploaded` di-backfill ke `processing` dan dihapus dari CHECK.
- `source_object_key`, `original_filename`, `mime_type`, `size_bytes`, `language` (default `id`), `academic_year`, `valid_from`, `valid_until`.
- `extraction` nullable; `extraction_metadata` JSONB bertipe.
- `extraction_char_count`, `extraction_byte_count` nullable.
- `failure_code` nullable; `extracted_at`, `approved_at`, `published_at`, `superseded_at`, `archived_at` nullable.
- `reviewed_by`, `published_by` nullable FK `users`.
- `previous_extraction_sha256` char(64) nullable, regex `^[0-9a-f]{64}$`: null bila belum pernah ada extraction sebelum koreksi/reprocess; tidak dipasangkan wajib dengan reason.
- `latest_extraction_transition_reason` nullable, 3..500 karakter; menyimpan alasan koreksi/reprocess terakhir. Audit history tetap otoritatif.
- `version_notes` text nullable, CHECK `char_length(version_notes) BETWEEN 1 AND 2000` (migration `000013_knowledge_version_notes`). Nilai di-trim di service; kosong menjadi null. Ini metadata advisory untuk review/audit, tidak masuk `extraction`, `extraction_metadata`, chunk, embedding, atau retrieval.

Constraint penting:

- `status = 'published'` mensyaratkan `published_at` dan `approved_at` terisi.
- Partial unique index `knowledge_versions_single_published_uidx` pada `(document_id) WHERE status = 'published'`.
- Trigger immutability melindungi `created_by`, `source_object_key`, `original_filename`, `mime_type`, `size_bytes`; content terminal (`rejected`, `published`, `superseded`, `archived`) dan transisi ke state terminal tidak dapat mengubah extraction/metadata/validity.
- Perubahan koreksi/reprocess/archive menulis `audit_logs` dengan aktor, waktu, alasan, dan hash terkait.

### 4.3 `knowledge_chunks`

- `version_id`, `sequence` (unik per versi), `content`, `metadata` JSONB, `created_at`.
- `search_vector` tsvector generated untuk PostgreSQL FTS (`to_tsvector('simple', coalesce(content, ''))`).
- `embedding` vector nullable tanpa dimensi. Kolom ini sengaja dibiarkan unresolved sampai keputusan Gate 3A/ADR-009; migration v1 tidak menambah dimensi, provider, model, atau vector index.
- Chunk dibentuk saat publish dari snapshot extraction (maks. 1,000 chunk, maks. 1,200 code point per chunk) dan dipertahankan saat versi superseded/archived.

### 4.4 `knowledge_reviews`

Riwayat review per versi:

- `version_id`, `reviewer_id`, `decision` (`approved`, `changes_requested`, `rejected`), `notes` (maks. 2,000), `created_at`.
- Index `knowledge_reviews_version_created_idx` pada `(version_id, created_at DESC, id DESC)` untuk urutan deterministik.
- Record review tidak dihapus; audit keputusan tetap tersedia.

### 4.5 `knowledge_ingestion_jobs`

Antrean extraction berbasis PostgreSQL:

- `id`, `version_id` FK, `job_kind` (`extract`).
- `state`: `queued`, `leased`, `succeeded`, `failed`, `cancelled`.
- `attempts` (0..3), `max_attempts` (1..3, default 3), CHECK `attempts <= max_attempts`.
- `available_at`, `lease_owner`, `lease_expires_at`; CHECK lease hanya ada saat `state = 'leased'` dan selalu lengkap saat leased.
- `fencing_generation` bigint `> 0`; dinaikkan saat claim untuk menolak tulisan worker lama.
- `last_error_code`, `created_at`, `updated_at`, `finished_at`.
- Partial unique index aktif pada `(version_id, job_kind) WHERE state IN ('queued', 'leased')`; claim index pada `(state, available_at, id)`.

### 4.6 `knowledge_intake_requests`

Idempotensi dan tracking unggahan:

- `id`, `created_by` FK, `operation` (`create_document`, `create_version`), `scope_key` (`global` untuk create_document, `document:{uuid}` untuk create_version).
- `idempotency_key` 1..128; `upload_attempts` 1..3; `request_fingerprint` dan `file_sha256` SHA-256 lowercase.
- `planned_document_id`, `planned_version_id`, `planned_object_key` disimpan sejak reservasi.
- `document_id`, `version_id` nullable FK yang terisi saat baris final ada.
- `state`: `in_progress`, `completed`, `unmatched`; `in_progress_until`.
- `response_status`, `response_json`, `created_at`, `completed_at`.
- UNIQUE `(created_by, operation, scope_key, idempotency_key)`.
- CHECK `completed` mensyaratkan `response_json`, `completed_at`, `document_id`, `version_id`, dan ID final sama dengan ID terencana.

Reservasi in-progress commit terpisah; update ke completed, baris dokumen/versi, job, snapshot respons, dan audit unggah commit atomik. Lookup server-authoritative dapat menandai reservasi kedaluwarsa sebagai `unmatched` hanya setelah TTL, lalu retry memakai key dan identitas terencana yang sama.

### 4.7 Field turunan Gen6 pada API

- `latest_review_decision` (document summary/detail): nullable; diambil dari review terbaru versi terbaru (`ORDER BY created_at DESC, id DESC LIMIT 1`). Null berarti versi terbaru belum pernah direview. Nilai tidak pernah disimpulkan dari `document.status` atau `latest_version_status`; status `pending_review` dengan `changes_requested` adalah putaran koreksi, sedangkan `pending_review` dengan null adalah belum direview. Filter list mencocokkan nilai ini secara exact dan mengecualikan baris null.
- `content_sha256` (version summary/detail): hash SHA-256 extraction saat ini; null sebelum extraction pertama dan setelah reprocess membersihkan extraction.
- `reviews` (version detail): riwayat review terbaru lebih dulu (`created_at DESC, id DESC`), berisi `decision`, `notes`, `reviewer_id`, `reviewer_display_name`, `created_at`; dibatasi 100 baris terbaru.
- `review_count` (version detail): total tidak terbatas via `count(*) OVER ()`; UI dapat menampilkan "N total, terbaru 100".
- `last_review` tetap review terbaru atau null dan sama dengan `reviews[0]` bila ada.

## 5. Configuration and audit

- `ai_provider_configs`
- `ai_model_configs`
- `embedding_configs`
- `bot_settings`
- `unit_fallback_contacts`
- `audit_logs`

Credential provider harus dienkripsi atau disimpan melalui secret management; jangan simpan plaintext di tabel biasa. Audit knowledge mencatat unggahan, koreksi extraction (hash sebelumnya/pengganti, aktor, waktu, alasan), review, publish, reprocess, archive (alasan dan status versi terdampak).

## 6. Data design rules

- Gunakan UUID sebagai primary key.
- Gunakan foreign keys untuk relasi penting.
- Gunakan JSONB untuk metadata yang benar-benar dinamis, bukan menggantikan seluruh relational model.
- Terapkan soft delete/retensi audit bila ada kebutuhan audit/restore. Source object knowledge dipertahankan setelah archive.
- Timestamp disimpan konsisten dalam UTC.
- Simpan original timezone untuk jadwal yang perlu ditampilkan lokal.
- Terapkan tenant/scope filters pada query repository/service.
- Gunakan migration versioning.
- Gunakan transaction boundary untuk publish dan outbox.

## 7. Conversation state

PostgreSQL menjadi source of truth. Redis dapat menyimpan cache, lock, debounce, dan ephemeral state. Redis restart tidak boleh menghilangkan conversation history. Ingestion knowledge tidak membutuhkan Redis.

## 8. Embedding data (Gate 3A — belum diimplementasikan)

Rencana data embedding (provider, model, dimension, created_at, chunk/version reference) tetap berada di bawah Gate 3A/DLV-06 yang berstatus `BLOCKED`. Tidak ada provider, model, dimensi, tabel config terpakai, atau vector index yang ditetapkan di skema v1 selain kolom nullable `knowledge_chunks.embedding` yang sengaja unresolved. Jangan mencampur embedding dari model/dimensi berbeda tanpa strategi pemisahan dan re-index setelah Gate 3A disetujui.
