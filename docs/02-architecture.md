# 02 — System Architecture

## 1. Architecture decision

Gunakan **monorepo + modular monolith Go backend + dedicated Python ADK runtime + Next.js frontend**, dijalankan sebagai container terpisah dengan Docker Compose.

Monorepo adalah strategi pengelolaan source code. Container adalah unit runtime/deployment. Satu monorepo tidak berarti satu container.

## 2. Logical components

### Frontend — Next.js
- Admin dashboard dan chat interface.
- Vercel AI SDK UI untuk streaming dan interactive chat state.
- Mengonsumsi Go API.
- Tidak memanggil ADK secara langsung dari browser.

### Main backend — Go + Gin
- Authentication/authorization integration.
- User, role, permission, scope.
- Education units dan departments.
- Conversations, contacts, messages.
- WhatsApp adapter dan webhook.
- Knowledge document lifecycle.
- Business rules dan data access.
- Queue orchestration.
- Agent Runtime Gateway.
- Audit dan reporting.

Go adalah pemilik business data dan business rules.

### Agent runtime — Python + Google ADK
- Menjalankan agent dan sub-agent.
- Mengatur reasoning, delegation, dan tool execution.
- Mengelola ADK session/execution state.
- Memanggil tools yang diizinkan.
- Tidak memiliki akses database bebas untuk mengubah business data.
- Tidak menjadi sumber utama conversation history aplikasi.

### Infrastructure
- PostgreSQL + pgvector: source of truth aplikasi dan vector retrieval.
- Redis: queue, cache, lock, temporary state.
- Cloudflare R2: selected production knowledge object storage (private bucket/prefix; `KNOWLEDGE_STORAGE_DRIVER=r2`; separate private R2 backup bucket/prefix) per owner event `e5856`, using private S3-compatible object storage behind the Go `ObjectStore` contract (ADR-010). Default remains the local filesystem named volume covered by encrypted WS2 backups; production selects `KNOWLEDGE_STORAGE_DRIVER=r2` only for API and knowledge-worker. The Compose profile uses `docker-compose.r2.yml` with no local `knowledgedata` volume; `fs` remains the fallback shape. PostgreSQL, Redis, WAHA, and ADK stay local/unchanged. Gate 6 and live R2 activation remain owner-controlled.
- WAHA: WhatsApp channel tahap awal.
- Reverse proxy: HTTPS dan routing.

## 3. Runtime topology

```text
Internet
   |
Reverse Proxy (80/443)
   |---- app.domain       -> web:3000
   |---- api.domain       -> api:8080
   |---- wa webhook       -> api:8080/webhooks/whatsapp
                            |
                       Docker network
                            |
             +--------------+--------------+
             |              |              |
           web            api       agent-runtime
                            |              |
                       PostgreSQL       DeepSeek
                            |
                          Redis
                            |
                          WAHA
                            |
                     WhatsApp network

Cloudflare R2 (private knowledge bucket plus separate private backup bucket/prefix, ADR-010; live R2 remains unverified until owner approval) and model APIs are external services.
```

ADK runtime sebaiknya tidak diekspos langsung ke internet. Hanya Go API yang dapat mengakses endpoint internal ADK.

## 4. Request flow — dashboard

1. Browser mengirim request ke Next.js/Go API.
2. Go memvalidasi identity, permission, dan scope.
3. Go membuat atau mengambil conversation.
4. Go membuat agent execution request.
5. ADK menjalankan agent dan tools.
6. ADK menghasilkan event.
7. Go menerjemahkan event ke stream contract frontend.
8. Next.js/Vercel AI SDK UI merender status dan jawaban.
9. Go menyimpan message, execution metadata, dan audit yang relevan.

## 5. Request flow — WhatsApp

1. WAHA mengirim webhook ke Go.
2. Go memvalidasi webhook dan deduplicate provider event.
3. Go menyimpan inbound message.
4. Go memasukkan pekerjaan ke queue.
5. Worker memproses conversation secara berurutan.
6. Go memanggil ADK runtime.
7. ADK mengembalikan hasil.
8. Go menyimpan jawaban dan membuat outbound delivery record.
9. Go mengirim pesan melalui WhatsApp adapter.
10. Delivery status dicatat.

## 6. Reliability patterns

- Webhook idempotency menggunakan provider event/message ID.
- Persist inbound sebelum enqueue.
- Per-conversation ordering/lock.
- Retry dengan exponential backoff dan batas percobaan.
- Dead-letter handling untuk job yang gagal permanen.
- Outbox pattern untuk outbound messages.
- Timeout per request/tool/provider.
- Correlation ID dari ingress sampai outbound.
- Health checks dan graceful shutdown.

## 7. State ownership

| State/data | Owner |
|---|---|
| Users, roles, permissions | Go/PostgreSQL |
| Education units/departments | Go/PostgreSQL |
| Conversation history | Go/PostgreSQL |
| Message delivery | Go/PostgreSQL |
| Knowledge lifecycle | Go/PostgreSQL |
| Agent run/session | ADK runtime, dengan metadata referensi di Go |
| Long-term approved knowledge | PostgreSQL metadata/queue + source objects in local filesystem named volume (default `fs`) or private Cloudflare R2 (`r2`, ADR-010) behind the Go `ObjectStore` contract; selected production R2 profile (`e5856`) uses private knowledge bucket/prefix with separate private R2 backup bucket/prefix, 30-day R2 retention, no 30-day local VPS archive |
| Queue/locks/cache | Redis |

ADK session ID harus dikaitkan dengan `conversation_id` aplikasi. Session ADK tidak menggantikan tabel messages.

## 8. Scaling path

MVP:
- Satu VPS.
- Satu deployment Docker Compose.
- Service containers terpisah.

Saat beban meningkat:
- Scale web/API/agent runtime secara independen.
- Pindahkan PostgreSQL ke managed database atau server terpisah bila perlu.
- Pisahkan worker dari API.
- Pertimbangkan message broker lebih kuat hanya jika Redis queue tidak lagi memadai.
- Jangan memperkenalkan Kubernetes sebelum ada kebutuhan operasional yang jelas.
