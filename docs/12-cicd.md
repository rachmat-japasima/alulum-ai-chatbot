# 12 — CI/CD

## 1. Goals

Satu monorepo, tetapi build dan deployment per service. Perubahan frontend tidak perlu memaksa rebuild agent runtime jika tidak ada dependency contract yang berubah.

## 2. Pipeline stages

1. Detect changed paths.
2. Lint and format.
3. Unit tests.
4. Contract validation.
5. Integration tests where applicable.
6. Build Docker images.
7. Tag images with commit SHA/release version.
8. Push to container registry.
9. Deploy selected services to VPS.
10. Health checks.
11. Smoke tests.
12. Rollback on failed deployment where possible.

## 3. Path-based build

| Changed path | Required pipeline |
|---|---|
| `apps/web/**` | Web lint/test/build |
| `services/api/**` | Go test/build |
| `services/agent-runtime/**` | Python lint/test/build |
| `packages/contracts/**` | Contract validation + dependent service tests |
| `database/migrations/**` | Migration validation and controlled deploy |
| `infrastructure/**` | Compose/config validation |

## 4. Image strategy

- Build images in CI.
- Push to registry.
- VPS pulls immutable tags.
- Avoid compiling large workloads on a small production VPS.
- Pin base images and dependencies.

## 5. Secrets

GitHub Actions secrets should include only deployment credentials and required registry credentials. Runtime secrets should be provisioned securely on VPS.

Never commit:
- `.env`
- private SSH keys
- API keys
- WAHA credentials
- database passwords
- signing secrets

## 6. Database migrations

- Migrations are versioned.
- Backup before risky migrations.
- Prefer backward-compatible expand/contract migrations.
- Do not automatically roll back destructive migrations.
- Run migration once, not once per replica/container.

## 7. Deployment strategy

MVP may use controlled restart deployment. Blue/green or rolling deployment can be added when availability requirements justify it.

## 8. Rollback

- Keep previous known-good image tags.
- Roll back application containers independently.
- Database rollback requires explicit migration safety assessment.
- Verify service health and message processing after rollback.
