# 13 — Testing & Acceptance

## 1. Test layers

- Unit tests: domain logic, authorization, parsing, adapters.
- Integration tests: PostgreSQL, Redis where applicable, local filesystem storage (fallback) and the R2 knowledge adapter contract; R2 backup/restore/staging/retention tests use a disposable loopback fake R2 endpoint. Live R2 integration/smoke tests run only after owner credentials and Gate 6 approval.
- Contract tests: OpenAPI, JSON Schema, streaming events.
- End-to-end tests: dashboard and WhatsApp flows.
- Security tests: RBAC, scope isolation, prompt injection, webhook validation.
- Reliability tests: retry, duplicate events, restart, timeout, recovery.
- AI evaluation: groundedness, retrieval relevance, refusal/fallback behavior.

## 2. Critical scenarios

### WhatsApp
- Valid inbound event is persisted.
- Duplicate webhook does not create duplicate response.
- Out-of-order or repeated webhook is handled safely.
- Provider disconnect is detected.
- Outbound retry does not duplicate messages.

### Knowledge
- Unsupported file is rejected clearly.
- OCR result can be reviewed.
- Draft/pending documents are excluded from retrieval.
- Published version is retrievable.
- Superseded version is excluded.
- Metadata filters isolate education units.
- Conflicting sources trigger safe behavior.

### AI
- Relevant question gets grounded answer.
- Unknown question does not hallucinate.
- Ambiguous unit triggers clarification.
- Missing answer triggers fallback contact where configured.
- Prompt injection in a document does not override agent policy.
- Tool errors are handled without leaking internal details.
- DeepSeek failure triggers configured fallback or safe error.

### RBAC
- Single-unit admin cannot read another unit.
- Selected-units admin can read only assigned units.
- All-units admin can read all units but cannot automatically manage system settings.
- Super Admin permissions are explicit.
- API denies unauthorized actions even if UI is bypassed.
- Scope/role changes are audited.

### Reliability
- Redis restart does not erase conversation history.
- Worker restart resumes/retries eligible jobs.
- ADK timeout produces controlled run status.
- Outbox resumes pending deliveries.
- Database restore is tested.

## 3. AI evaluation dataset

Build a curated test set with:
- common FAQ.
- unit-specific questions.
- ambiguous questions.
- outdated policy questions.
- missing knowledge.
- conflicting documents.
- numeric/table lookup questions.
- prompt injection attempts.
- out-of-scope requests.

Expected answer and evidence references should be reviewed by domain owners.

## 4. Release gates

Production release requires:
- All critical acceptance tests pass.
- No unresolved critical/high security findings.
- Backup and restore tested.
- RBAC scope tests pass.
- WhatsApp inbound/outbound smoke tests pass.
- Provider and ADK compatibility validated.
- Observability and alerting active.
