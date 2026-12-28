# ADR-009 — LLM dan Embedding Providers

- Status: Partially Open — Gate 3A hybrid/evaluation parked by owner event `e5508` (2026-12-26); owner event `e5879` (2026-12-27) approved dark Option B implementation only (semantic verifier + configurable RRF weights); FTS-only default remains active; production activation remains parked and Gate 6 remains closed
- Date: 2026-12-03
- Updated: 2026-12-28

> Owner disposition (owner event `e5508`): Gate 3A dark hybrid/evaluation is parked. Current and ongoing retrieval is FTS-only with `KNOWLEDGE_EMBEDDING_ENABLED=false`. No further provider or evaluation calls are authorized; there is no technical PASS and no final 62-row test. The dark schema/worker/CLI code below remains merged but disabled; production activation stays parked. Provider-profile details are retained for historical traceability, not as an active approval.
>
> Owner approval (owner event `e5879`, 2026-12-27): approve Option B dark implementation only — hosted semantic evidence-sufficiency verifier in Go retrieval plus configurable FTS/vector RRF weights for dev-only calibration. Approval is default-off (`KNOWLEDGE_VERIFIER_ENABLED=false`, RRF `1.0/1.0`), authorizes no live provider calls, no final locked-test run, and no production activation. Gate 6 remains CLOSED / NOT APPROVED; production activation and any live dev calibration remain separate owner gates.

## Decision

- DeepSeek adalah primary LLM provider.
- LLM integration harus melalui provider abstraction.
- OCR/Vision menggunakan provider adapter; DeepSeek Vision/OCR menjadi kandidat utama sesuai validasi.
- Historical Gate 3A embedding profile selection (parked, retained for traceability; all 1024 dimensions, seeded `candidate`, dark and disabled):
  - Primary: Voyage `voyage-4-lite` (`11111111-1111-4111-8111-111111111111`).
  - Fallback: NeuralWatt `qwen3-embedding-8b` (`22222222-2222-4222-8222-222222222222`), OpenAI-compatible `/embeddings` with fixed Qwen3 query instruction.
  - Evaluation comparison only: Voyage `voyage-4` (`33333333-3333-4333-8333-333333333333`); never enqueued by publish.
- `KNOWLEDGE_EMBEDDING_ENABLED=false` default keeps v1 FTS-only retrieval and gates only the embedding worker and hybrid retrieval; migration `000015` still applies unconditionally to create dark storage with candidate profiles only. `evaluate-corpus` is gated by `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true` and a non-production `APP_ENV`, not by `KNOWLEDGE_EMBEDDING_ENABLED`. Owner event `e5508` parked hybrid/evaluation and provider spend, so there are no further provider/evaluation calls, and production activation/cutover remains parked.
- Dark Option B (owner event `e5879`, default off): semantic evidence-sufficiency verifier runs after scoped published/validity-filtered candidate retrieval and before final truncation, using a stdlib `net/http` OpenAI-compatible JSON chat-completions adapter (no new Go dependency), fixed prompt version `knowledge-verifier-v1`, top 5–8 candidate titles/content with untrusted-data delimiters and strict JSON `{"verdict":"sufficient"|"insufficient"}`. Only `sufficient` returns ranked candidates; `insufficient` returns empty and every error/timeout/cancellation/malformed/401/403/429/5xx/network/invalid response fails closed to empty with metadata-only reason code, never falling back to unfiltered FTS/hybrid. Verdict and confidence are never exposed in the API response; request/response contract is unchanged.
- RRF weights `KNOWLEDGE_RRF_FTS_WEIGHT` and `KNOWLEDGE_RRF_VECTOR_WEIGHT` default `1.0/1.0` (identical ranking to legacy equal-weight RRF `k=60`), must be finite non-negative, and apply only to the dark hybrid path and evaluation calibration. `KNOWLEDGE_VERIFIER_ENABLED=true` is rejected when `APP_ENV=production`.

## Rules

- Jangan mencampur embedding model/dimensi/adapter_version berbeda dalam satu profile, vector index, atau query. Setiap profile memiliki partial HNSW cosine index sendiri (`vector(1024)`) dan identity provider/model/dimension/adapter_version immutable setelah ada job atau vector.
- Kredensial provider (`VOYAGE_API_KEY`, `NEURALWATT_API_KEY`) hanya lewat environment/secret manager; `NEURALWATT_API_BASE_URL` wajib diisi sebelum fallback NeuralWatt dapat memanggil provider. Verifier memakai kredensial khusus `KNOWLEDGE_VERIFIER_API_KEY` beserta `KNOWLEDGE_VERIFIER_API_BASE`, `KNOWLEDGE_VERIFIER_MODEL`, `KNOWLEDGE_VERIFIER_TIMEOUT`, `KNOWLEDGE_VERIFIER_MAX_ATTEMPTS`, `KNOWLEDGE_VERIFIER_MAX_CANDIDATES`, `KNOWLEDGE_VERIFIER_MAX_OUTPUT_TOKENS`, `KNOWLEDGE_VERIFIER_RETRY_BASE`, `KNOWLEDGE_VERIFIER_PROMPT_VERSION`; tidak memakai ulang `AGENT_LLM_*` atau kredensial Voyage/NeuralWatt. Tidak ada secret di database, log, repo, atau laporan.
- Adapter memvalidasi cardinality, dimensi 1024, nilai finite, dan norm non-nol lalu menormalisasi L2; retry hanya untuk error transien dengan bounded backoff; log tidak memuat secret, header, konten, query, atau vector. Verifier juga membatasi timeout (default 3s, maks 10s), attempts (default 1, maks 3), output tokens (default 64, rentang 16–256), dan response size; observability-nya hanya metadata (provider, model, prompt version, token usage, latency, status/error code, verdict/abstain/fallback counts) tanpa query, chunk, prompt, respons, endpoint, atau secret.
- Eval verifier artifacts hanya menyimpan hash deterministik input dan verdict (`sufficient`/`insufficient`), tanpa query/konten; eval default memakai fake/cached verifier tanpa panggilan provider. Semua test/provider CI memakai fake server; 70 baris dev boleh dikalibrasi, 31 baris locked test tidak boleh dibaca/diubah sampai final run yang disetujui terpisah.

## Parked production activation checklist (not active under owner event `e5508`; e5879 allows dark code only)

- Tool/function calling, streaming, structured output, context limits, rate limits, and token usage reporting for LLM providers.
- Locked fixture evaluation for `voyage-4-lite` hybrid, `voyage-4` comparison, and `qwen3-embedding-8b` fallback (access/quality unverified), using the approved metrics/thresholds, frozen corpus manifest, and no live paid calls in CI. Parked: no technical PASS and no final 62-row test were produced.
- Similarity floor calibration on a dev split only, plus no-answer and leakage gates.
- Provider terms/data retention review and cost cap based on dry-run token estimate.
- Pre-live-call confirmations required before any hosted verifier/embedding live call: exact provider/model and pricing, data terms and retention, approved timeout, cost cap, and expected volume. No live call may run without those confirmations and explicit owner approval; CI uses fake/cached providers only.
- Dev-only calibration uses the 70-row dev split and must not read/modify the 31 locked test rows. The final locked-test run remains a separate gate after strategy freeze, with thresholds unchanged.
- Production activation/cutover (Gate 6) remains CLOSED / NOT APPROVED and separate from dark implementation approval `e5879`; production forbids `KNOWLEDGE_VERIFIER_ENABLED=true` and keeps `KNOWLEDGE_EMBEDDING_ENABLED=false`.
