# 09 — API & Service Contracts

## 1. Public API ownership

Go API adalah public application API. Browser dan WhatsApp adapter berkomunikasi dengan Go. Python ADK runtime hanya menerima request internal yang telah divalidasi.

## 2. API conventions

- Prefix: `/api/v1`
- JSON request/response.
- UTC timestamps dalam ISO 8601.
- Consistent error envelope.
- Pagination koleksi memakai `limit` (1..100) dan `offset` (>= 0) dengan `meta.pagination {limit, offset, total}`.
- Request ID dan trace ID.
- Idempotency key untuk operasi yang dapat diulang.
- OpenAPI sebagai kontrak REST kanonik: [`packages/contracts/openapi/openapi.yaml`](../packages/contracts/openapi/openapi.yaml). Dokumen ini merangkum knowledge v1 dan tidak menduplikasi seluruh schema.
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

Error knowledge juga membawa `X-Request-ID` dan `X-Trace-ID` pada response.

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

### Knowledge (15 operasi, version-addressed)

Semua operasi berada di bawah `/api/v1`, terautentikasi, dan ber-tag OpenAPI `Knowledge`. Otorisasi memakai permission principal pada unit dokumen:

| No. | Method dan path | Permission | Sukses (`data`) |
|---:|---|---|---|
| 1 | `GET /knowledge/intake-policy` | authenticated | `KnowledgeIntakePolicy` |
| 2 | `GET /knowledge/intake-requests/{idempotency_key}?operation=&document_id=` | authenticated, baris milik requester | `KnowledgeIntakeLookup` |
| 3 | `POST /knowledge/documents` | `knowledge.create` pada unit | `CreateKnowledgeIntakeResult` (201) |
| 4 | `GET /knowledge/documents` | `knowledge.read` | `KnowledgeDocumentSummary[]` + `PageMeta` |
| 5 | `GET /knowledge/documents/{id}` | `knowledge.read` | `KnowledgeDocumentDetail` |
| 6 | `GET /knowledge/documents/{id}/versions` | `knowledge.read` | `KnowledgeVersionSummary[]` + `PageMeta` |
| 7 | `POST /knowledge/documents/{id}/versions` | `knowledge.create` pada unit | `CreateKnowledgeIntakeResult` (201) |
| 8 | `GET /knowledge/documents/{id}/versions/{version_id}` | `knowledge.read` | `KnowledgeVersionDetail` |
| 9 | `GET /knowledge/documents/{id}/versions/{version_id}/extraction` | `knowledge.read` | `KnowledgeExtractionPreview` |
| 10 | `PUT /knowledge/documents/{id}/versions/{version_id}/extraction` | `knowledge.review` | `KnowledgeExtractionUpdateResult` |
| 11 | `POST /knowledge/documents/{id}/versions/{version_id}/review` | `knowledge.review` | `KnowledgeReviewResult` |
| 12 | `POST /knowledge/documents/{id}/versions/{version_id}/publish` | `knowledge.publish` | `KnowledgeVersionResult` |
| 13 | `POST /knowledge/documents/{id}/versions/{version_id}/reprocess` | `knowledge.create` | `KnowledgeReprocessResult` (202) |
| 14 | `GET /knowledge/documents/{id}/versions/{version_id}/source` | `knowledge.read` | bytes (bukan JSON) |
| 15 | `POST /knowledge/documents/{id}/archive` | `knowledge.publish` | `KnowledgeArchiveResult` |

Aturan operasional:

- Setiap operasi version-addressed mencari versi berdasarkan tuple `(document_id={id}, version_id={version_id})`, lalu mengotorisasi unit dokumen yang di-join. Versi dari dokumen lain menghasilkan `404 KNOWLEDGE_VERSION_NOT_FOUND`.
- Permission hilang: `403 FORBIDDEN` dengan `details.required_permission`. Scope unit di luar wewenang: `403 SCOPE_FORBIDDEN` dengan details resource. Filter `education_unit_id` eksplisit di luar scope juga `SCOPE_FORBIDDEN`.
- Archive memakai permission `knowledge.publish` yang sudah ada; tidak ada `knowledge.archive`.
- Source download tetap tersedia untuk dokumen/versi archived dan unpublished bagi principal dengan `knowledge.read`.
- `POST /internal/v1/knowledge/search` adalah kontrak internal ADK-ke-Go (bukan public route) dan tetap FTS-only.

#### Upload: header, multipart, dan batas

`POST /knowledge/documents` dan `POST /knowledge/documents/{id}/versions` wajib:

- `Idempotency-Key`: 1..128 karakter `[A-Za-z0-9._-]`, scoped ke uploader + operation scope (`scope_key` global untuk create document, `document:{uuid}` untuk create version). Reuse key yang sama hanya selama hasil belum terkonfirmasi.
- `Knowledge-Upload-Attempt`: integer 1..3 untuk budget POST logis. Header ini tidak masuk fingerprint semantik.
- Body `multipart/form-data` dengan file part dan field sesuai `CreateKnowledgeDocumentRequest` / `CreateKnowledgeVersionRequest` (`additionalProperties: false`, field/part duplikat atau tak dikenal ditolak). `version_notes` opsional di-trim, kosong menjadi null, maksimal 2,000 Unicode code point; lebih dari itu `400 INVALID_REQUEST` dengan `details.field="version_notes"` dan `details.maximum=2000`. Notes masuk fingerprint idempotensi tetapi tidak pernah masuk extraction/chunk/retrieval.
- File hanya TXT, MD, CSV, atau DOCX; tipe deklarasi dan bytes harus cocok dengan ekstensi; MIME kanonik disimpan.
- Batas eksak: file **25,000,000 byte** (`413 FILE_TOO_LARGE`), envelope multipart **27,000,000 byte** (`413 REQUEST_TOO_LARGE`), body read deadline Go **120 detik** (`408 REQUEST_TIMEOUT`). Parser memakai streaming `MultipartReader`, bukan `ParseMultipartForm`.

`PUT .../extraction` adalah JSON `UpdateKnowledgeExtractionRequest` (`expected_revision`, `text`, `reason` 3..500): teks 1..1,200,000 code point dan maksimal 5,242,880 byte UTF-8; body JSON maksimal **12,582,912 byte** (`413 EXTRACTION_TOO_LARGE`), deadline baca Go **120 detik**. `POST .../review`, `POST .../publish`, `POST .../reprocess`, dan `POST .../archive` memakai JSON dengan `expected_revision` sesuai kontrak.

BFF Next.js:

- Meng-export GET, POST, dan PUT; allowlist semua rute knowledge.
- Meneruskan multipart apa adanya (boundary dipertahankan, tanpa `Content-Type` JSON buatan) dan meneruskan `Idempotency-Key`, `Knowledge-Upload-Attempt`, `content-type`. Attempt hilang/invalid ditolak `400` tanpa disintesis.
- Menegakkan batas 27,000,000 byte multipart dan 12,582,912 byte extraction; kelebihan menghasilkan `413` lokal dengan `ErrorResponse` bersama. Media type salah menghasilkan `415` lokal. `Content-Length` di atas cap ditolak segera; body streamed yang melewati cap dihentikan dan dipetakan ke `413`.
- Memakai signal upstream **125 detik** agar `408 REQUEST_TIMEOUT` dari Go menang; abort klien/upstream sebelum itu menjadi `503 API_UNAVAILABLE`.
- Meneruskan response header `content-type`, `content-disposition`, `content-length`, `cache-control`, `x-request-id`, `x-trace-id`, dan `x-idempotency-replay`. Response source tetap bytes mentah dan tidak diparse sebagai JSON.

#### Envelope koleksi dan detail

Koleksi dokumen dan versi memakai persis bentuk:

```text
{ "data": [...], "meta": { "request_id": "...", "trace_id": "...", "pagination": { "limit": 50, "offset": 0, "total": 0 } } }
```

Tidak ada field `items` dan tidak ada `pagination` di dalam `data`. `KnowledgeDocumentPage` dan `KnowledgeVersionPage` adalah object `additionalProperties: false` dengan required `[data, meta]`; `meta` adalah `PageMeta` dengan `pagination` dari `packages/contracts/schemas/pagination.v1.schema.json`.

Detail resource memakai `{ "data": <resource>, "meta": ResourceMeta }` dengan `request_id` dan `trace_id`. Source download tidak memakai envelope JSON.

#### Filter, urutan, dan field Gen6

`GET /knowledge/documents` mendukung filter independen:

- `status` (`KnowledgeDocumentStatus`: library/retrieval state).
- `latest_version_status` (`KnowledgeVersionStatus`: workflow queue state).
- `latest_review_decision`: `approved` | `changes_requested` | `rejected`, exact match pada keputusan review terbaru version terbaru (review dengan `created_at DESC, id DESC` terbaru). Nilai null tidak cocok dan dikecualikan. Kombinasi `latest_version_status=pending_review&latest_review_decision=changes_requested` memilih putaran koreksi dengan total/pagination SQL eksak. Nilai tidak valid menghasilkan `400 INVALID_DECISION`, message "Choose approve, request changes, or reject.", details `{"parameter":"latest_review_decision","allowed":["approved","changes_requested","rejected"]}`.
- `has_published_version`, `job_attention`, `education_unit_id`, `category`, `q`.
- `limit` 1..100 default 50, `offset` >= 0 default 0; urutan `updated_at DESC, id DESC`. Versi urut `version_number DESC, id DESC`.

Field Gen6 wajib ada dengan null union:

- `KnowledgeDocumentSummary` dan `KnowledgeDocumentDetail`: `latest_review_decision` nullable, diturunkan dari review terbaru version terbaru, tidak pernah disimpulkan dari `document.status`.
- `KnowledgeVersionSummary` dan `KnowledgeVersionDetail`: `content_sha256` nullable (null sebelum extraction atau setelah reprocess membersihkan extraction; sama dengan hash audit/detail saat extraction ada) dan `version_notes` nullable (maks. 2,000).
- `KnowledgeVersionDetail`: `reviews` (array terbaru lebih dulu, maks. 100 baris, tiap row `KnowledgeReviewSummary` berisi decision, notes, reviewer_id, reviewer_display_name, created_at), `review_count` (total tidak terbatas), `last_review` (review terbaru atau null), `extraction_metadata` bertipe, dan `previous_extraction_sha256` nullable. Alasan koreksi/reprocess hanya di `extraction_metadata.latest_extraction_transition_reason`.

#### Source download

Response sukses `GET .../source` adalah bytes dengan header:

```http
Content-Type: <MIME kanonik tersimpan>
Content-Disposition: attachment; filename="safe-ascii-fallback.ext"; filename*=UTF-8''<nama asli percent-encoded RFC 5987>
Content-Length: <panjang bytes objek>
X-Content-Type-Options: nosniff
Cache-Control: private, no-store
X-Request-ID: <request id>
X-Trace-ID: <trace id>
```

Nama berkas asli direduksi ke basename (kedua gaya slash); CR, LF, NUL, kontrol lain, dan nama kosong ditolak saat upload. Range/resume tidak didukung v1. Objek hilang: `404 SOURCE_OBJECT_NOT_FOUND` (JSON). Storage outage: `503 STORAGE_UNAVAILABLE`. Ukuran metadata/storage tidak cocok: `503 STORAGE_INTEGRITY_ERROR`. Semua error tetap JSON meskipun sukses berupa binary.

#### Recovery, konflik, dan error aman

- Setiap mutasi mengembalikan `revision` dan status terkini. `409 REVISION_CONFLICT` membawa `resource_type`, `current_revision`, `expected_revision`, `current_status`, dan `latest_version_status`; klien cukup melakukan satu recovery read.
- Recovery per operasi: extraction edit refetch metadata (hash sama + pending_review = selesai); review cocokkan keputusan/status (jika status/review sama = selesai); publish jika target sudah published/superseded = selesai; reprocess jika status processing dengan job aktif = selesai; archive jika dokumen archived = selesai. Double submit tidak boleh membuat transisi/job kedua.
- Idempotency upload: key + fingerprint sama dalam state `in_progress` -> `409 IDEMPOTENCY_IN_PROGRESS` dengan `Retry-After: 1`. Selesai -> response 201 terekam diputar ulang dengan header `X-Idempotency-Replay: true` (deterministik bahkan setelah extraction/archive). Fingerprint berbeda pada scope sama -> `409 IDEMPOTENCY_KEY_REUSED`. Key yang sama di operation scope lain independen.
- Lookup-before-retry: setiap kali hasil upload ambigu (timeout, network failure, 408, 5xx), UI menonaktifkan retry dan memanggil `GET /knowledge/intake-requests/{idempotency_key}?operation=...` (plus `document_id` untuk create_version). `found=true, state=completed` -> tampilkan dokumen tanpa retry. `found=true, state=in_progress` -> tetap polling, retry nonaktif. `found=false` -> lookup selesai dan retry manual dengan key yang sama boleh bila attempt < 3. Setelah tiga attempt tanpa konfirmasi -> `409 UPLOAD_ATTEMPTS_EXHAUSTED` / UI meminta bantuan administrator; key itu tidak dipakai POST lagi. Lookup scoped ke `created_by` + operation scope dan tidak mengekspos unggahan pengguna lain.
- Error aman memakai kodea stabil dari kontrak (`INVALID_REQUEST`, `INVALID_MULTIPART`, `MISSING_FILE`, `INVALID_PAGINATION`, `INVALID_STATUS`, `INVALID_DECISION`, `INVALID_REASON`, `INVALID_EXTRACTION_WINDOW`, `FORBIDDEN`, `SCOPE_FORBIDDEN`, `KNOWLEDGE_DOCUMENT_NOT_FOUND`, `KNOWLEDGE_VERSION_NOT_FOUND`, `SOURCE_OBJECT_NOT_FOUND`, `REQUEST_TIMEOUT`, `INVALID_STATE_TRANSITION`, `REVISION_CONFLICT`, `IDEMPOTENCY_KEY_REUSED`, `IDEMPOTENCY_IN_PROGRESS`, `UPLOAD_ATTEMPTS_EXHAUSTED`, `REQUEST_TOO_LARGE`, `FILE_TOO_LARGE`, `EXTRACTION_TOO_LARGE`, `UNSUPPORTED_MEDIA_TYPE`, `UNSUPPORTED_FILE_TYPE`, `INVALID_FILE_ENCODING`, `EXTRACTION_EMPTY`, `EXTRACTION_CHUNK_LIMIT`, `INVALID_VALIDITY_WINDOW`, `EDUCATION_UNIT_UNAVAILABLE`, `INTERNAL_ERROR`, `KNOWLEDGE_UNAVAILABLE`, `STORAGE_UNAVAILABLE`, `STORAGE_INTEGRITY_ERROR`). Pesan parser/storage mentah, path filesystem, object key, dan credential tidak pernah diserialisasi ke browser.

### AI
- `/ai/runs`
- `/ai/runs/{id}`
- `/ai/usage`

### Channel
- `/webhooks/whatsapp`
- `/channels`
- `/channels/{id}/status`

Endpoint non-knowledge lainnya dirinci melalui OpenAPI.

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

Knowledge search internal memakai `POST /internal/v1/knowledge/search` dengan bearer service authentication; runtime hanya mengirim `request_id`, `query` ter-trim, dan `limit`. Go mencari published-only FTS dalam scope unit terotorisasi dan mengembalikan maksimal lima chunk dengan metadata sumber stabil dan konten maksimal 1,200 karakter. Detail kontrak ada di [`packages/contracts/README.md`](../packages/contracts/README.md) dan schema `events/knowledge-search.*.v1.schema.json`.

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
