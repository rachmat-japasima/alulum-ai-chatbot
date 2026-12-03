# 08 — Data Model (Logical)

Dokumen ini mendefinisikan domain dan entitas logis. Ini belum merupakan migration SQL final.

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

- `knowledge_documents`
- `knowledge_document_versions`
- `knowledge_chunks`
- `knowledge_tables`
- `knowledge_table_columns`
- `knowledge_table_rows`
- `knowledge_reviews`
- `knowledge_sources`

Dokumen dan versi harus terpisah agar version history dan publish lifecycle dapat diaudit.

## 5. Configuration and audit

- `ai_provider_configs`
- `ai_model_configs`
- `embedding_configs`
- `bot_settings`
- `unit_fallback_contacts`
- `audit_logs`

Credential provider harus dienkripsi atau disimpan melalui secret management; jangan simpan plaintext di tabel biasa.

## 6. Data design rules

- Gunakan UUID sebagai primary key.
- Gunakan foreign keys untuk relasi penting.
- Gunakan JSONB untuk metadata yang benar-benar dinamis, bukan menggantikan seluruh relational model.
- Terapkan soft delete bila ada kebutuhan audit/restore.
- Timestamp disimpan konsisten dalam UTC.
- Simpan original timezone untuk jadwal yang perlu ditampilkan lokal.
- Terapkan tenant/scope filters pada query repository/service.
- Gunakan migration versioning.
- Gunakan transaction boundary untuk publish dan outbox.

## 7. Conversation state

PostgreSQL menjadi source of truth. Redis dapat menyimpan cache, lock, debounce, dan ephemeral state. Redis restart tidak boleh menghilangkan conversation history.

## 8. Embedding data

Simpan:
- provider
- model
- dimension
- created_at
- chunk/version reference

Jangan mencampur embedding dari model/dimensi berbeda dalam satu vector index tanpa strategi pemisahan dan re-index.
