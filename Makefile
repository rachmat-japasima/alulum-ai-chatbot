SHELL := /bin/bash
PROJECT := alulum-local-core
A38_OVERRIDE := $(if $(filter 1,$(KNOWLEDGE_A38)),-f deployments/compose/docker-compose.a38.yml)
COMPOSE := ALULUM_LOCAL_PROJECT=$(PROJECT) docker compose --project-name $(PROJECT) -f deployments/compose/docker-compose.yml $(A38_OVERRIDE) --env-file .env.local
COMPOSE_NO_ENV := ALULUM_LOCAL_PROJECT=$(PROJECT) docker compose --project-name $(PROJECT) -f deployments/compose/docker-compose.yml $(A38_OVERRIDE)
VOLUMES := alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata alulum-local-core-wahasessiondata
# Start only services whose optional binaries exist in this checkout; the
# Compose definitions stay complete for rendered static checks and integrated
# trees, while a pre-integration checkout still gets a healthy local-up.
LOCAL_UP_SERVICES := postgres redis migrate auth-migrate api knowledge-worker agent-runtime web seed embedding-harness waha-harness
ifneq ($(wildcard services/api/cmd/whatsapp-worker/main.go),)
LOCAL_UP_SERVICES += whatsapp-worker
endif
ifneq ($(wildcard services/api/cmd/knowledge-embedding-worker/main.go),)
LOCAL_UP_SERVICES += knowledge-embedding-worker
endif

.PHONY: local-config local-project-check local-up local-down local-status local-logs local-test local-waha-test local-embed local-embedding-test local-seed local-reset

local-config:
	@bash scripts/local/generate-env.sh

local-project-check:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@actual="$$(COMPOSE_PROJECT_NAME=hostile ALULUM_LOCAL_PROJECT=hostile $(COMPOSE) config --format json | jq -r '.name')"; \
	[ "$$actual" = "$(PROJECT)" ] || { echo "hostile COMPOSE_PROJECT_NAME/ALULUM_LOCAL_PROJECT redirected the project to '$$actual'" >&2; exit 1; }; \
	COMPOSE_PROJECT_NAME=hostile ALULUM_LOCAL_PROJECT=hostile $(COMPOSE) config --format json | jq -e --arg project "$(PROJECT)" '.name == $$project and .networks.internal.name == ($$project + "-internal") and .volumes.pgdata.name == ($$project + "-pgdata") and .volumes.redisdata.name == ($$project + "-redisdata") and .volumes.agentdata.name == ($$project + "-agentdata") and .volumes.knowledgedata.name == ($$project + "-knowledgedata")' >/dev/null || { echo "hostile COMPOSE_PROJECT_NAME/ALULUM_LOCAL_PROJECT changed rendered resource names" >&2; exit 1; }; \
	echo "ok: --project-name and ALULUM_LOCAL_PROJECT pin project $(PROJECT) resources under hostile env"

local-up:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) up -d --wait $(LOCAL_UP_SERVICES)

local-down:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) down --remove-orphans

local-status:
	$(COMPOSE) ps

local-logs:
	$(COMPOSE) logs --no-color --tail=200

local-test:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	bash scripts/local/acceptance.sh

 local-waha-test:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@echo "explicit test-only deterministic WAHA acceptance (base compose + docker-compose.waha-test.yml)"
	WAHA_ACCEPTANCE=1 bash scripts/local/acceptance-waha.sh

local-embed:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@test -f services/api/cmd/knowledge-embed/main.go || { echo "knowledge-embed is unavailable until Anvil Gate 3A binary is integrated" >&2; exit 1; }
	@echo "explicit Gate 3A admin CLI (ARGS='status|backfill --profile <uuid> [--dry-run]|requeue --profile <uuid>|evaluate --manifest <path>')"
	$(COMPOSE) run --rm --entrypoint /app/knowledge-embed knowledge-embedding-worker $(ARGS)

local-embedding-test:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@echo "explicit test-only deterministic embedding acceptance (requires integrated Gate 3A binaries; local fake provider only)"
	bash scripts/local/acceptance-embedding.sh

local-seed:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) run --rm seed

local-reset:
	@test "$$CONFIRM" = "1" || { echo "refusing reset: re-run as 'make local-reset CONFIRM=1'" >&2; exit 1; }
	@echo "Removing project $(PROJECT) resources, then only these volumes:"
	@echo "  containers: postgres redis migrate auth-migrate api knowledge-worker knowledge-embedding-worker whatsapp-worker agent-runtime web seed embedding-harness waha-harness waha-real"
	@echo "  network: $(PROJECT)-internal"
	@echo "  optional real-WAHA volume removed only when present and project-labeled: alulum-local-core-wahasessiondata"
	@for v in $(VOLUMES); do echo "  $$v"; done
	$(COMPOSE_NO_ENV) down --remove-orphans
	@for v in $(VOLUMES); do \
		if docker volume inspect "$$v" >/dev/null 2>&1; then \
			label=$$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$$v"); \
			if [ "$$label" != "$(PROJECT)" ]; then \
				echo "refusing to remove $$v: compose project label is '$$label', expected '$(PROJECT)'" >&2; \
				exit 1; \
			fi; \
			case "$$v" in \
				$(PROJECT)-*) docker volume rm "$$v" >/dev/null ;; \
				*) echo "refusing unexpected volume name $$v" >&2; exit 1 ;; \
			esac; \
			echo "removed volume $$v"; \
		else \
			echo "volume $$v does not exist; nothing to remove"; \
		fi; \
	done
