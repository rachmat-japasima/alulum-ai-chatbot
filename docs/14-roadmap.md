# 14 — Development Roadmap

Roadmap ini adalah urutan delivery. Durasi final perlu disesuaikan dengan resource tim dan hasil technical spike.

## Phase 0 — Architecture validation

- Confirm domain terminology and unit list.
- Prototype Go ↔ ADK Python communication.
- Validate DeepSeek with ADK: tool calling, streaming, structured output.
- Validate Vercel AI SDK UI custom backend stream.
- Validate WAHA webhook and outbound.
- Decide authentication mechanism for Go API.
- Confirm embedding provider/model.
- Confirm VPS capacity and backup target.

Exit criteria: technical risks utama teruji dan keputusan OPEN memiliki owner.

## Phase 1 — Foundation

- Monorepo setup.
- Go API skeleton and modular structure.
- Next.js application skeleton.
- Python ADK runtime skeleton.
- Docker Compose local/staging.
- PostgreSQL + pgvector and Redis.
- CI checks.
- Authentication, RBAC, scope model.
- Education units and departments.

Exit criteria: user dapat login dan backend menegakkan permission/scope.

## Phase 2 — WhatsApp integration

- WAHA adapter.
- Webhook validation.
- Inbound persistence.
- Deduplication/idempotency.
- Conversation mapping.
- Outbound outbox and delivery status.
- Queue and per-conversation ordering.

Exit criteria: pesan masuk dan keluar stabil tanpa duplicate processing.

## Phase 3 — Knowledge management

- R2 integration.
- Document upload.
- File validation.
- Extraction/OCR pipeline.
- Admin review UI.
- Versioning and publish lifecycle.
- Chunking and embedding.
- Search preview.

Exit criteria: hanya approved/published knowledge dapat digunakan retrieval.

## Phase 4 — AI Customer Service MVP

- ADK Python Customer Service Agent.
- DeepSeek integration.
- Tool registry.
- Hybrid retrieval.
- Unit detection and clarification.
- Fallback contact.
- Evidence references.
- Dashboard chat streaming.
- WhatsApp AI response.

Exit criteria: grounded response, safe fallback, source traceability.

## Phase 5 — Dashboard and operations

- Conversation monitoring.
- Knowledge review workflow.
- User and scope management.
- Audit log.
- Delivery status.
- Usage and cost metrics.
- Health monitoring.

Exit criteria: admin dapat mengoperasikan sistem tanpa akses langsung ke database/server.

## Phase 6 — Hardening and production

- Load and concurrency testing.
- Security review.
- Prompt injection tests.
- Retry/DLQ/recovery.
- Backup and restore.
- Monitoring/alerting.
- Production deployment and handover.

Exit criteria: production acceptance checklist passed.

## Future phases — Platform expansion

- Specialist multi-agent.
- Department routing.
- Unified multi-channel inbox.
- Admission/PPDB workflows.
- Academic and student service modules.
- Additional integrations.
- Advanced reporting and analytics.

Future features require separate requirements and acceptance criteria before implementation.

> Human takeover dan return-to-AI bukan future phase: keduanya termasuk scope MVP sesuai keputusan owner D-03 dan sudah diimplementasikan secara deterministik; unified multi-channel inbox tetap future.
