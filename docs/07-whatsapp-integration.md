# 07 — WhatsApp Integration

## 1. Strategy

Gunakan WAHA sebagai implementasi channel awal. Business logic tidak boleh bergantung langsung pada bentuk webhook atau SDK WAHA.

Siapkan adapter interface agar provider dapat diganti atau ditambah dengan WhatsApp Business Cloud API.

## 2. Adapter responsibilities

Contoh interface konseptual:

```go
type WhatsAppAdapter interface {
    ParseWebhook(payload []byte, headers map[string]string) (InboundEvent, error)
    SendText(ctx context.Context, req SendTextRequest) (SendResult, error)
    SendMedia(ctx context.Context, req SendMediaRequest) (SendResult, error)
    GetConnectionStatus(ctx context.Context) (ConnectionStatus, error)
}
```

Interface ini adalah contoh desain, bukan kode final.

## 3. Normalized inbound event

Normalisasi event provider ke model internal:
- provider
- provider_event_id
- provider_message_id
- sender
- recipient
- message_type
- text
- media reference
- timestamp
- raw payload reference (jika diperlukan dan aman)

Simpan provider ID untuk idempotency.

## 4. Webhook handling

Webhook handler harus:
1. Memvalidasi signature/token sesuai kemampuan provider.
2. Memvalidasi payload.
3. Melakukan deduplication.
4. Persist inbound event/message.
5. Enqueue processing job.
6. Mengembalikan HTTP response dengan cepat.

Jangan menjalankan LLM atau OCR di dalam request webhook.

## 5. Outbound delivery

Gunakan outbox pattern:
- Simpan outbound message intent.
- Worker mengirim pesan.
- Simpan provider response dan delivery status.
- Retry hanya untuk error yang retryable.
- Gunakan idempotency/provider correlation bila tersedia.
- Hindari duplicate reply akibat retry.

## 6. Future Cloud API

Cloud API menjadi adapter lain dengan kontrak yang sama. Migrasi provider tidak boleh memerlukan perubahan pada Customer Service Agent atau business rules.

## 7. Operational security

- WAHA tidak boleh diekspos tanpa proteksi.
- Gunakan credential/token yang kuat.
- Batasi akses dashboard WAHA.
- Gunakan internal Docker network bila memungkinkan.
- Simpan secret di environment/secret manager, bukan repository.
- Monitor session status dan webhook failures.
- `whatsapp-worker` menjalankan heartbeat status sesi: probe `GET /api/sessions/<WAHA_SESSION>` terautentikasi `X-Api-Key` setiap `WHATSAPP_STATUS_INTERVAL` (default `30s`, harus positif). Probe sukses memperbarui `channels.status` dan `updated_at` (`WORKING` -> `active`/connected, status non-`WORKING` -> `disconnected`/degraded). Error transport, timeout, non-2xx, payload rusak, atau sesi hilang/tidak cocok tidak mengubah baris channel sehingga observasi menua secara jujur dan memicu aturan stale yang ada; webhook `session.status` dan verifikasi HMAC tidak berubah. Healthcheck worker tetap bebas WAHA, dan log probe tidak pernah memuat API key, materi sesi, URL endpoint, atau respons mentah provider.
