# ADR-003 — Google ADK Python sebagai Agent Runtime

- Status: Accepted, subject to technical validation
- Date: 2026-12-03

## Context

Platform memerlukan single-agent MVP dengan kemungkinan multi-agent orchestration di masa depan. Python dipilih untuk memanfaatkan ekosistem AI dan integrasi document/AI yang luas.

## Decision

Gunakan dedicated Python service dengan Google ADK untuk agent execution. Go tetap menjadi backend utama.

## Consequences

- Python service tidak public-facing.
- Go memanggil ADK melalui internal authenticated API.
- ADK mengelola agent execution/session, bukan source of truth conversation.
- Tools yang mengakses data bisnis harus melewati Go authorization.
- DeepSeek compatibility wajib divalidasi melalui prototype.
- Dua runtime menambah deployment, monitoring, dan operational overhead.
