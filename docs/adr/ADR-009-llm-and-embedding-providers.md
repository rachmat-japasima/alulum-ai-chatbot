# ADR-009 — LLM dan Embedding Providers

- Status: Partially Open — Gate 3A hybrid/evaluation parked by owner event `e5508` (2026-12-26); FTS-only retrieval remains active; production activation remains parked
- Date: 2026-12-03
- Updated: 2026-12-26

> Owner disposition (owner event `e5508`): Gate 3A dark hybrid/evaluation is parked. Current and ongoing retrieval is FTS-only with `KNOWLEDGE_EMBEDDING_ENABLED=false`. No further provider or evaluation calls are authorized; there is no technical PASS and no final 62-row test. The dark schema/worker/CLI code below remains merged but disabled; production activation stays parked. Provider-profile details are retained for historical traceability, not as an active approval.

## Decision

- DeepSeek adalah primary LLM provider.
- LLM integration harus melalui provider abstraction.
- OCR/Vision menggunakan provider adapter; DeepSeek Vision/OCR menjadi kandidat utama sesuai validasi.
- Historical Gate 3A embedding profile selection (parked, retained for traceability; all 1024 dimensions, seeded `candidate`, dark and disabled):
  - Primary: Voyage `voyage-4-lite` (`11111111-1111-4111-8111-111111111111`).
  - Fallback: NeuralWatt `qwen3-embedding-8b` (`22222222-2222-4222-8222-222222222222`), OpenAI-compatible `/embeddings` with fixed Qwen3 query instruction.
  - Evaluation comparison only: Voyage `voyage-4` (`33333333-3333-4333-8333-333333333333`); never enqueued by publish.
- `KNOWLEDGE_EMBEDDING_ENABLED=false` default keeps v1 FTS-only retrieval and gates only the embedding worker and hybrid retrieval; migration `000015` still applies unconditionally to create dark storage with candidate profiles only. `evaluate-corpus` is gated by `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true` and a non-production `APP_ENV`, not by `KNOWLEDGE_EMBEDDING_ENABLED`. Owner event `e5508` parked hybrid/evaluation and provider spend, so there are no further provider/evaluation calls, and production activation/cutover remains parked.

## Rules

- Jangan mencampur embedding model/dimensi/adapter_version berbeda dalam satu profile, vector index, atau query. Setiap profile memiliki partial HNSW cosine index sendiri (`vector(1024)`) dan identity provider/model/dimension/adapter_version immutable setelah ada job atau vector.
- Kredensial provider (`VOYAGE_API_KEY`, `NEURALWATT_API_KEY`) hanya lewat environment/secret manager; `NEURALWATT_API_BASE_URL` wajib diisi sebelum fallback NeuralWatt dapat memanggil provider. Tidak ada secret di database, log, repo, atau laporan.
- Adapter memvalidasi cardinality, dimensi 1024, nilai finite, dan norm non-nol lalu menormalisasi L2; retry hanya untuk error transien dengan bounded backoff; log tidak memuat secret, header, konten, query, atau vector.

## Parked production activation checklist (not active under owner event `e5508`)

- Tool/function calling, streaming, structured output, context limits, rate limits, and token usage reporting for LLM providers.
- Locked fixture evaluation for `voyage-4-lite` hybrid, `voyage-4` comparison, and `qwen3-embedding-8b` fallback (access/quality unverified), using the approved metrics/thresholds, frozen corpus manifest, and no live paid calls in CI. Parked: no technical PASS and no final 62-row test were produced.
- Similarity floor calibration on a dev split only, plus no-answer and leakage gates.
- Provider terms/data retention review and cost cap based on dry-run token estimate.
