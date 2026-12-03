# ADR-001 — Monorepo dan Container Boundaries

- Status: Accepted
- Date: 2026-12-03

## Context

Frontend, Go backend, dan Python ADK runtime merupakan bagian dari satu platform dan memiliki kontrak yang saling terkait. Tim membutuhkan koordinasi perubahan yang mudah, tetapi service tetap perlu dirilis dan dijalankan secara independen.

## Decision

Gunakan satu monorepo. Jalankan setiap runtime sebagai container terpisah.

## Consequences

Positive:
- Perubahan lintas service dapat dikoordinasikan.
- Shared API/event contracts mudah direview.
- CI dapat menggunakan path-based jobs.
- Deployment service tetap independen.

Negative:
- Repository membutuhkan struktur dan ownership yang disiplin.
- CI harus mendeteksi dependency antar path.
- Monorepo tidak boleh menjadi alasan mencampur dependency Go, Python, dan Node.

## Runtime boundary

- `web`: Next.js.
- `api`: Go + Gin.
- `agent-runtime`: Python + ADK.
- `worker`: proses background; image dapat berbagi dengan Go API.
- `postgres`, `redis`, `waha`, `proxy`: infrastructure containers.
