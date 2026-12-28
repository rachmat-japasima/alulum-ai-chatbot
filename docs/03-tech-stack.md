# 03 — Technology Stack

## 1. Stack baseline

| Layer | Teknologi | Tanggung jawab |
|---|---|---|
| Frontend | Next.js + TypeScript | Dashboard dan chat |
| AI UI | Vercel AI SDK UI | Chat state, streaming, interactive parts |
| Main API | Go + Gin | Business API dan authorization |
| Agent runtime | Python + Google ADK | Agent execution/orchestration |
| Primary LLM | DeepSeek API | Reasoning dan generation |
| Database | PostgreSQL | Application data |
| Vector search | pgvector | Semantic retrieval |
| Cache/queue | Redis | Cache, lock, job queue |
| Object storage | Default: local filesystem named volume; production selected profile: Cloudflare R2 private knowledge bucket/prefix (`KNOWLEDGE_STORAGE_DRIVER=r2`, owner event `e5856`, ADR-010) via S3-compatible MinIO Go client; separate private R2 backup bucket/prefix; no 30-day local VPS archive | Dokumen sumber knowledge; `fs` default dicakup backup terenkripsi WS2; R2 dibatasi bucket private, prefix, key immutable, conditional write tanpa overwrite; profil R2 produksi memakai bucket knowledge privat terpisah dari bucket backup terenkripsi; PostgreSQL/Redis/WAHA/ADK tetap lokal; Gate 6/live R2 tetap menunggu persetujuan owner |
| WhatsApp | WAHA | Channel adapter tahap awal |
| Reverse proxy | Caddy atau Nginx | TLS dan routing |
| Deployment | Docker Compose | Container orchestration satu VPS |
| CI/CD | GitHub Actions | Test, build, deploy |

## 2. Vercel AI SDK

Vercel AI SDK digunakan terutama pada frontend untuk:
- Chat UI state.
- Streaming response.
- Rendering text dan structured data.
- Menampilkan status tool/agent yang aman.
- Mengonsumsi custom backend stream.

Vercel AI SDK bukan agent runtime utama dalam arsitektur ini. Agent orchestration berada di Google ADK Python.

Backend Go menjadi perantara antara frontend dan ADK. Go menerjemahkan event internal ADK ke stream protocol yang digunakan frontend.

## 3. Go + Gin

Go digunakan untuk:
- REST API.
- Domain/business logic.
- Authorization.
- Database transactions.
- WhatsApp adapter.
- Background workers.
- Knowledge lifecycle.
- Agent gateway.

Gunakan modular package boundaries. Hindari membuat satu package global yang berisi seluruh business logic.

## 4. Google ADK Python

ADK digunakan untuk:
- Agent definition.
- Agent orchestration.
- Tool calling.
- Session/execution lifecycle.
- Multi-agent delegation pada fase berikutnya.

Jangan menjadikan ADK sebagai tempat menyimpan semua data bisnis atau sebagai pengganti backend Go.

## 5. Provider abstraction

LLM dan OCR/Vision harus diakses melalui interface/provider configuration agar provider dapat diganti.

Primary provider: DeepSeek. Fallback provider: TBD dan harus ditetapkan setelah evaluasi biaya, kualitas, latency, dan kompatibilitas tool calling.

Catat provider, model, prompt version, token usage, latency, dan error untuk setiap execution yang relevan.

## 6. Version pinning

- Pin versi runtime dan dependencies.
- Gunakan lockfile untuk Node/Python.
- Gunakan Go modules.
- Catat embedding model dan vector dimension.
- Jangan mengubah embedding model pada index yang sama tanpa migration/re-index strategy.
- Hindari tag image `latest` untuk production deployment.
