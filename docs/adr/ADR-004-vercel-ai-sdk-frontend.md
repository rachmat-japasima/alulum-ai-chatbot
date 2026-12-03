# ADR-004 — Vercel AI SDK untuk Frontend

- Status: Accepted
- Date: 2026-12-03

## Context

Next.js dashboard membutuhkan streaming chat dan interactive AI UI. Agent orchestration dijalankan oleh ADK Python.

## Decision

Gunakan Vercel AI SDK UI pada Next.js. Go menjadi stream gateway dan menerjemahkan ADK events ke format stream yang kompatibel.

## Consequences

- Browser tidak memanggil ADK secara langsung.
- Frontend tidak bergantung pada struktur internal ADK.
- Event contract antara Go dan frontend harus versioned.
- UI menampilkan progress/status aman, bukan private chain-of-thought.
