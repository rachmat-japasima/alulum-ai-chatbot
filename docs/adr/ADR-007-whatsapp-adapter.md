# ADR-007 — WhatsApp Adapter: WAHA First

- Status: Accepted for MVP
- Date: 2026-12-03

## Context

WAHA dipilih untuk integrasi awal. Ke depannya platform dapat beralih atau menambah WhatsApp Business Cloud API.

## Decision

Gunakan adapter interface dan normalized event model. WAHA menjadi provider pertama.

## Consequences

- Business logic tidak bergantung pada payload WAHA.
- Webhook disimpan dan dideduplicate sebelum diproses.
- Outbound memakai outbox pattern.
- Cloud API dapat ditambahkan sebagai adapter lain.
- WAHA session reliability dan production suitability harus dimonitor.
