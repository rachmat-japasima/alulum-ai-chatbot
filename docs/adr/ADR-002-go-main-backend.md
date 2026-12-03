# ADR-002 — Go sebagai Main Backend

- Status: Accepted
- Date: 2026-12-03

## Context

Platform akan berkembang melampaui chatbot menjadi platform layanan pendidikan. Business API perlu tetap independen dari framework agent.

## Decision

Gunakan Go + Gin sebagai main application backend dan pemilik business logic/data.

## Consequences

- Semua transaksi dan business rules utama berada di Go.
- Go menjadi public API untuk frontend.
- Go menjadi ingress webhook WhatsApp.
- Go memvalidasi authorization dan scope.
- Agent mengakses business capabilities melalui tools/API yang dikontrol Go.
- Python ADK tidak menjadi pemilik data transaksi aplikasi.
