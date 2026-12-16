SHELL := /bin/bash
PROJECT := alulum-local-core
A38_OVERRIDE := $(if $(filter 1,$(KNOWLEDGE_A38)),-f deployments/compose/docker-compose.a38.yml)
COMPOSE := docker compose --project-name $(PROJECT) -f deployments/compose/docker-compose.yml $(A38_OVERRIDE) --env-file .env.local
COMPOSE_NO_ENV := docker compose --project-name $(PROJECT) -f deployments/compose/docker-compose.yml $(A38_OVERRIDE)
VOLUMES := alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata alulum-local-core-wahasessiondata

.PHONY: local-config local-project-check local-up local-down local-status local-logs local-test local-waha-test local-seed local-reset

local-config:
	@bash scripts/local/generate-env.sh

local-project-check:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@actual="$$(COMPOSE_PROJECT_NAME=hostile $(COMPOSE) config --format json | jq -r '.name')"; \
	[ "$$actual" = "$(PROJECT)" ] || { echo "hostile COMPOSE_PROJECT_NAME redirected the project to '$$actual'" >&2; exit 1; }; \
	echo "ok: --project-name keeps project $(PROJECT) with COMPOSE_PROJECT_NAME=hostile"

local-up:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) up -d --wait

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

local-seed:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) run --rm seed

local-reset:
	@test "$$CONFIRM" = "1" || { echo "refusing reset: re-run as 'make local-reset CONFIRM=1'" >&2; exit 1; }
	@echo "Removing project $(PROJECT) resources, then only these volumes:"
	@echo "  containers: postgres redis migrate auth-migrate api knowledge-worker whatsapp-worker agent-runtime web seed waha-harness waha-real"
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
