# ADR-010 — Cloudflare R2 Object Storage

- Status: Accepted (owner `e5856`, 2026-12-27)
- Date: 2026-12-27

## Decision

- Cloudflare R2 is the production object storage for knowledge source documents behind the existing Go `knowledge.ObjectStore` contract. The local filesystem adapter stays the default (`KNOWLEDGE_STORAGE_DRIVER=fs`) and unchanged for local development and existing deployments; production selects `KNOWLEDGE_STORAGE_DRIVER=r2`.
- Only the Go API and `services/api/cmd/knowledge-worker` receive the server-only R2 configuration (`KNOWLEDGE_R2_ENDPOINT`, `KNOWLEDGE_R2_BUCKET`, optional `KNOWLEDGE_R2_PREFIX`, `KNOWLEDGE_R2_REGION` default `auto`, `KNOWLEDGE_R2_ACCESS_KEY_ID`, `KNOWLEDGE_R2_SECRET_ACCESS_KEY`). Web and other services must not receive these credentials. Secrets, endpoint, bucket, keys, and raw R2 responses are never logged or returned in errors.
- Use the S3-compatible MinIO Go client (`github.com/minio/minio-go/v7`) with static SigV4 credentials instead of a hand-rolled signing implementation. It is a focused object-storage SDK and the only new dependency family for this adapter.

## Storage boundaries and safety

- The bucket is private with no public access or public bucket policy. An object key remains the existing opaque immutable key (`knowledge/<unit>/<doc>/v<N>/<uuid>.<ext>`), optionally mapped under `KNOWLEDGE_R2_PREFIX`; no path or key is derived from an uploaded filename. `ObjectStat.Key` remains the caller key.
- R2 bucket versioning is not required because keys are immutable. No object is overwritten or mutated in place.
- `Put` accepts at most the 25 MB file-size contract, validates key/content type/size and exact byte count, and streams a single conditional `PUT` with `If-None-Match: *`. A conflicting existing key (`412`/`409`) or size/integrity mismatch maps to `STORAGE_INTEGRITY_ERROR`; no multipart upload is used at the 25 MB ceiling because a single R2 PUT supports up to 5 GiB. A future limit above that ceiling needs multipart with conditional completion.
- `Open`/`Stat`/`Delete` map missing objects to `SOURCE_OBJECT_NOT_FOUND`, and auth/network/timeout/5xx failures to `STORAGE_UNAVAILABLE`, matching the filesystem adapter's stream and cancellation semantics.
- Runtime API/worker use the owner-accepted bucket-scoped static R2 `Object Read & Write` token for the private knowledge bucket (owner decision `e5889`, #382). It includes `DeleteObject`, accepted with compensating controls: root-only credential, only `api` and `knowledge-worker` receive it, runtime code does not call `Delete`, the bucket remains private with no public access, and backups use a separate private bucket/token. `DeletableObjectStore.Delete` is implemented for explicit admin/cleanup tooling only and must not be called for ambiguous upload cleanup without proof no committed row references the object; a delete denial still maps to `STORAGE_UNAVAILABLE`. Temporary action-scoped credentials without delete are not implemented and remain a future option.
- Readiness/health checks are read-only (configuration validation plus bucket reachability via `HEAD`) and fail closed when R2 is unavailable. API `app.New` and knowledge-worker startup also run a bounded read-only startup check for `r2` (up to 3 attempts within a 10s total budget, 3s per attempt, 250ms/500ms backoff) so a transient cold-start DNS/TLS/R2 latency spike can recover, while persistent unavailability still returns `STORAGE_UNAVAILABLE`, fails startup, and closes allocated database/Redis/metrics resources; `fs` startup is unchanged. They never write, delete, list user data, or log secrets, endpoints, buckets, keys, or raw provider responses.

## Constraints and consequences

- The Cloudflare R2 free tier is 10 GB-month storage; source documents are small (max 25 MB each) but retention/cleanup must account for the bucket limit before production growth. Database, WAHA, and ADK remain local to the VPS architecture; R2 is only external object storage.
- R2 backups are a separate owner/Rig decision: this adapter does not replace encrypted database/volume backups, and no production Compose or backup script changes are made by this ADR. Applications store knowledge metadata in PostgreSQL and objects in R2; PostgreSQL remains the source of truth and R2 holds immutable source objects.
- Verification is local/unit-based (httptest/in-memory fake, no live R2 calls in default tests). Live R2 smoke requires the owner to supply a private bucket, static bucket-scoped `Object Read & Write` token/access keys, endpoint, prefix, and explicit authorization before any live call.
