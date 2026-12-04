# 09 — API & Service Contracts

## 1. Public API ownership

Go API adalah public application API. Browser dan WhatsApp adapter berkomunikasi dengan Go. Python ADK runtime hanya menerima request internal yang telah divalidasi.

## 2. API conventions

- Prefix: `/api/v1`
- JSON request/response.
- UTC timestamps dalam ISO 8601.
- Consistent error envelope.
- Pagination berbasis cursor atau limit/offset sesuai endpoint.
- Request ID dan trace ID.
- Idempotency key untuk operasi yang dapat diulang.
- OpenAPI sebagai kontrak REST.
- JSON Schema untuk event/payload lintas bahasa.

Contoh error envelope:

```json
{
  "error": {
    "code": "FORBIDDEN",
    "message": "You do not have permission to perform this action",
    "request_id": "..."
  }
}
```

## 3. API domain groups

### Auth and users
- `/auth/*`
- `/users`
- `/roles`
- `/permissions`

### Organization
- `/education-units`
- `/departments`
- `/unit-fallback-contacts`

### Conversations
- `/conversations`
- `/conversations/{id}/messages`
- `/conversations/{id}/events`

`POST /conversations/{id}/messages` wajib menerima `Idempotency-Key`. Key disimpan di PostgreSQL dengan scope conversation, memiliki masa simpan selama conversation, dan terikat pada fingerprint request kanonik. Duplikat identik mengembalikan execution yang sama. Duplikat berbeda payload menghasilkan `409 IDEMPOTENCY_KEY_REUSED`. Retry yang disengaja memakai key baru dan dapat mengirim `retry_of_run_id` untuk run terminal yang gagal, batal, atau timeout.

Run yang masih queued atau running dikembalikan sebagai `409 ACTIVE_EXECUTION` beserta identity dan statusnya. Hasil terminal direplay dari pesan yang tersimpan melalui format SSE yang sama. Go tidak menjalankan ulang ADK. Setelah process crash, recovery worker Go memakai lease PostgreSQL dan endpoint kontrol ADK privat untuk mengambil status terminal dan hasil yang tersimpan; lease yang kedaluwarsa tidak mengizinkan pengiriman ulang request agent.

### Knowledge
- `/knowledge/documents`
- `/knowledge/documents/{id}/versions`
- `/knowledge/documents/{id}/review`
- `/knowledge/documents/{id}/publish`
- `/knowledge/search-preview`

### AI
- `/ai/runs`
- `/ai/runs/{id}`
- `/ai/usage`

### Channel
- `/webhooks/whatsapp`
- `/channels`
- `/channels/{id}/status`

Endpoint final harus dirinci melalui OpenAPI sebelum frontend integration.

## 4. Internal ADK contract

Go memanggil Python melalui internal HTTP API atau mekanisme streaming internal yang disepakati.

`request_id` adalah UUID kanonik (lowercase, format 8-4-4-4-12) yang mengidentifikasi eksekusi Go dan menjadi idempotency scope. ID malformed menghasilkan `400 INVALID_REQUEST`; UUID valid yang tidak dikenal menghasilkan `404 RUN_NOT_FOUND` pada status dan tombstone pembatalan pada cancel.

Request fields:
- request_id (canonical UUID)
- trace_id
- conversation_id
- channel
- user_message
- locale
- validated_context
- validated_scope
- allowed_tools
- response_mode

Control endpoints (bearer service authentication):
- `GET /internal/v1/runs/{request_id}`
- `POST /internal/v1/runs/{request_id}/cancel`

`Idempotency-Key`, bila dikirim, harus sama dengan `request_id`; nilai kosong atau berbeda menghasilkan `400 INVALID_REQUEST`.

Response/event fields:
- run_id
- event_type
- agent_id
- status
- content_delta atau structured payload
- tool_name
- evidence references
- usage metadata
- error_code

Python tidak boleh menerima scope yang belum divalidasi oleh Go.

## 5. Streaming event contract

Event names awal:
- `run.started`
- `agent.started`
- `agent.status`
- `tool.started`
- `tool.completed`
- `message.delta`
- `message.completed`
- `run.completed`
- `run.failed`

Event contract harus versioned. Go bertanggung jawab menerjemahkan ADK events ke frontend stream format yang kompatibel dengan Vercel AI SDK UI.

## 6. Security

- Internal service authentication.
- Network isolation.
- Request size limits.
- Timeouts.
- Rate limits pada public endpoints.
- Authorization di Go untuk semua business operations.
- Jangan mengandalkan data permission dari client.
- Redact PII dan secret dari logs.
