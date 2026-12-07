SHELL := /bin/bash
COMPOSE := docker compose -f deployments/compose/docker-compose.yml --env-file .env.local
PROJECT := alulum-local-core
VOLUMES := alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata

.PHONY: local-config local-up local-down local-status local-logs local-test local-seed local-reset

local-config:
	@if [ -f .env.local ]; then echo ".env.local already exists; leaving it unchanged"; else \
		pg=$$(openssl rand -hex 16); \
		better=$$(openssl rand -hex 32); \
		ingress=$$(openssl rand -hex 32); \
		runtime=$$(openssl rand -hex 32); \
		go=$$(openssl rand -hex 32); \
		bootstrap=$$(openssl rand -hex 32); \
		sed \
			-e "s/__GENERATED_PG_PASSWORD__/$$pg/g" \
			-e "s/__GENERATED_BETTER_AUTH_SECRET__/$$better/g" \
			-e "s/__GENERATED_INGRESS_SECRET__/$$ingress/g" \
			-e "s/__GENERATED_RUNTIME_TOKEN__/$$runtime/g" \
			-e "s/__GENERATED_GO_INTERNAL_TOKEN__/$$go/g" \
			-e "s/__GENERATED_BOOTSTRAP_TOKEN__/$$bootstrap/g" \
			.env.local.example > .env.local; \
		chmod 600 .env.local; \
		echo "created .env.local (untracked, mode 600)"; \
	fi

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

local-seed:
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	$(COMPOSE) run --rm seed

local-reset:
	@test "$$CONFIRM" = "1" || { echo "refusing reset: re-run as 'make local-reset CONFIRM=1'" >&2; exit 1; }
	@test -f .env.local || { echo "missing .env.local: run 'make local-config' first" >&2; exit 1; }
	@echo "Removing project $(PROJECT) resources, then only these volumes:"
	@echo "  containers: postgres redis migrate auth-migrate api agent-runtime web seed"
	@echo "  network: $(PROJECT)-internal"
	@for v in $(VOLUMES); do echo "  $$v"; done
	$(COMPOSE) down --remove-orphans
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
