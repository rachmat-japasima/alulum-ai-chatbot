.PHONY: fmt vet test test-integration check build migrate-up docker-build

fmt:
	go fmt ./...

vet:
	go vet ./...

test:
	go test ./...

test-integration:
	test -n "$$TEST_DATABASE_URL"
	go test ./internal/conversations -run TestPostgresConversationAndExecutionPersistence -v
	go test ./internal/knowledge -run TestPostgresKnowledgeSearchAuthorizationAndPublicationFilters -v

check: fmt vet test

build:
	go build ./cmd/api ./cmd/migrate

migrate-up:
	go run ./cmd/migrate -direction up

docker-build:
	docker build --tag alulum-api:dev .
