# ADR-009 — LLM dan Embedding Providers

- Status: Partially Open
- Date: 2026-12-03

## Decision

- DeepSeek adalah primary LLM provider.
- LLM integration harus melalui provider abstraction.
- OCR/Vision menggunakan provider adapter; DeepSeek Vision/OCR menjadi kandidat utama sesuai validasi.
- Embedding provider/model masih perlu dikonfirmasi.

## Validation required

- Tool/function calling.
- Streaming.
- Structured output.
- Context limits.
- Rate limits and retry.
- Token usage reporting.
- Provider fallback behavior.
- Embedding quality for Indonesian and school terminology.
- Embedding dimensions and re-index strategy.

## Rule

Jangan mencampur embedding model/dimensi berbeda dalam satu vector index tanpa pemisahan atau migration.
