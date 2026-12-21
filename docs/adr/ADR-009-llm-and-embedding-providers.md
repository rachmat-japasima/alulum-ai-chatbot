# ADR-009 — LLM dan Embedding Providers

- Status: Partially Open (Gate 3A embedding profile decision approved for dark implementation + evaluation; production activation is a separate owner checkpoint)
- Date: 2026-12-03
- Updated: 2026-12-19

## Decision

- DeepSeek adalah primary LLM provider.
- LLM integration harus melalui provider abstraction.
- OCR/Vision menggunakan provider adapter; DeepSeek Vision/OCR menjadi kandidat utama sesuai validasi.
- Gate 3A embedding profiles (all 1024 dimensions, seeded `candidate`, dark by default):
  - Primary: Voyage `voyage-4-lite` (`11111111-1111-4111-8111-111111111111`).
  - Fallback: NeuralWatt `qwen3-embedding-8b` (`22222222-2222-4222-8222-222222222222`), OpenAI-compatible `/embeddings` with fixed Qwen3 query instruction.
  - Evaluation comparison only: Voyage `voyage-4` (`33333333-3333-4333-8333-333333333333`); never enqueued by publish.
- `KNOWLEDGE_EMBEDDING_ENABLED=false` default keeps v1 FTS-only retrieval. Dark schema/worker/CLI/hybrid code may be deployed behind the flag; production activation/cutover and any provider spend require a separate owner checkpoint after locked evaluation.

## Rules

- Jangan mencampur embedding model/dimensi/adapter_version berbeda dalam satu profile, vector index, atau query. Setiap profile memiliki partial HNSW cosine index sendiri (`vector(1024)`) dan identity provider/model/dimension/adapter_version immutable setelah ada job atau vector.
- Kredensial provider (`VOYAGE_API_KEY`, `NEURALWATT_API_KEY`) hanya lewat environment/secret manager; `NEURALWATT_API_BASE_URL` wajib diisi sebelum fallback NeuralWatt dapat memanggil provider. Tidak ada secret di database, log, repo, atau laporan.
- Adapter memvalidasi cardinality, dimensi 1024, nilai finite, dan norm non-nol lalu menormalisasi L2; retry hanya untuk error transien dengan bounded backoff; log tidak memuat secret, header, konten, query, atau vector.

## Validation required before production activation

- Tool/function calling, streaming, structured output, context limits, rate limits, and token usage reporting for LLM providers.
- Locked fixture evaluation for `voyage-4-lite` hybrid, `voyage-4` comparison, and `qwen3-embedding-8b` fallback (access/quality unverified), using the approved metrics/thresholds, frozen corpus manifest, and no live paid calls in CI.
- Similarity floor calibration on a dev split only, plus no-answer and leakage gates.
- Provider terms/data retention review and cost cap based on dry-run token estimate.
