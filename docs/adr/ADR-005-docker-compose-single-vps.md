# ADR-005 — Docker Compose pada Satu VPS

- Status: Accepted for MVP
- Date: 2026-12-03

## Context

MVP perlu deployment self-hosted dengan biaya operasional terkontrol. LLM dan object storage menggunakan cloud API.

## Decision

Gunakan satu Ubuntu VPS dan Docker Compose. Jalankan web, Go API, ADK runtime, PostgreSQL, Redis, WAHA, dan reverse proxy dalam container terpisah.

## Consequences

- Satu VPS adalah single point of failure.
- Database backup harus berada di luar VPS.
- Internal services tidak diekspos ke internet.
- Container memiliki health checks dan resource limits.
- Service dapat dipindahkan ke host lain di masa depan tanpa mengubah source layout.
- Kubernetes tidak digunakan pada MVP.
