# 11 — VPS Deployment

## 1. Deployment model

Satu Ubuntu VPS untuk tahap awal, menggunakan Docker Compose. Setiap aplikasi berjalan dalam container terpisah.

Monorepo tidak berarti satu container.

## 2. Container plan

| Service | Container | Catatan |
|---|---|---|
| Frontend | `web` | Next.js runtime |
| API | `api` | Go + Gin |
| Agent runtime | `agent-runtime` | Python + Google ADK |
| Worker | `worker` | Go worker; dapat memakai image API dengan command berbeda |
| Database | `postgres` | PostgreSQL + pgvector |
| Cache/queue | `redis` | Private network |
| WhatsApp | `waha` | Private/protected |
| Reverse proxy | `proxy` | Caddy/Nginx, public 80/443 |

Cloudflare R2 dan DeepSeek API adalah layanan eksternal, bukan container lokal.

## 3. Network exposure

Public:
- 80/443 melalui reverse proxy.
- SSH dengan firewall dan key authentication.

Private Docker network:
- Go API.
- ADK runtime.
- PostgreSQL.
- Redis.
- WAHA.
- Worker.

Jangan expose port PostgreSQL, Redis, ADK, atau WAHA tanpa alasan dan kontrol keamanan khusus.

## 4. Domain routing example

- `app.example.sch.id` → Next.js.
- `api.example.sch.id` → Go API.
- Webhook WAHA → endpoint Go API yang dilindungi.
- ADK runtime → internal hostname `agent-runtime:8000`, tanpa domain publik.

Domain final mengikuti domain yang disediakan owner.

## 5. Resource planning

Jangan menetapkan ukuran VPS final tanpa workload estimate. Pertimbangkan:
- concurrent conversations.
- jumlah agent runs bersamaan.
- ukuran dan jumlah dokumen.
- OCR throughput.
- database size dan retention.
- WAHA session behavior.
- memory limit per container.

LLM menggunakan cloud API sehingga GPU lokal tidak diperlukan untuk model inference.

## 6. Production requirements

- Pin image versions; hindari `latest`.
- Health checks.
- Restart policies.
- Resource limits.
- Persistent volumes.
- Database backup di luar VPS.
- Log rotation.
- Firewall.
- TLS.
- Monitoring disk, RAM, CPU, service health.
- Graceful shutdown: Compose `stop_grace_period` must exceed each service's internal shutdown budget (API > `SHUTDOWN_TIMEOUT`; knowledge workers cover `batch * shutdown_timeout` lease-release budgets; WhatsApp worker needs `WHATSAPP_WORKER_SHUTDOWN_TIMEOUT` >= max(5 claimed jobs x 5s = 25s inbound release, `WAHA_HTTP_TIMEOUT + 10s` = 20s outbox outcome transaction) with defaults and `stop_grace_period` above it; ADK keeps existing grace).
- Tested restore procedure.

## 7. Deployment sequence

1. Provision Ubuntu dan firewall.
2. Install Docker Engine dan Compose plugin.
3. Configure DNS dan TLS.
4. Prepare secrets/environment.
5. Start database and Redis.
6. Run database migrations.
7. Start Go API and ADK runtime.
8. Start worker and WAHA.
9. Start Next.js.
10. Verify health checks and smoke tests.
11. Verify WhatsApp webhook and outbound.
12. Verify backup.

## 8. Recovery

- Database restore instructions harus diuji.
- Redis data yang bersifat ephemeral boleh dibangun ulang; conversation source of truth tetap PostgreSQL.
- Outbox dan job state harus dapat dilanjutkan setelah restart.
- ADK execution yang terputus harus memiliki status terminal/recovery policy.
