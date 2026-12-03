.PHONY: fmt vet test check build migrate-up docker-build

fmt:
	go fmt ./...

vet:
	go vet ./...

test:
	go test ./...

check: fmt vet test

build:
	go build ./cmd/api ./cmd/migrate

migrate-up:
	go run ./cmd/migrate -direction up

docker-build:
	docker build --tag alulum-api:dev .
