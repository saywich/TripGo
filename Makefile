-include .env

export

export HTTP_READ_TIMEOUT=5s
export HTTP_READ_HEADER_TIMEOUT=2s
export HTTP_WRITE_TIMEOUT=10s
export HTTP_IDLE_TIMEOUT=60s
export IDEMPOTENCY_KEY_RETENTION=24h

.PHONY: migrate migrate-down migrate-status run test test-integration lint generate

migrate:
	goose -dir ./migrations postgres "$(DATABASE_URL)" up

migrate-down:
	goose -dir ./migrations postgres "$(DATABASE_URL)" down

migrate-status:
	goose -dir ./migrations postgres "$(DATABASE_URL)" status

run:
	go run ./cmd/trip-service $(ARGS)

test:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

test-integration:
	go test -race -tags=integration ./internal/repository/... ./internal/infra/kafka

lint:
	golangci-lint run

generate:
	go generate ./internal/usecase/... ./internal/http/trip/... ./internal/worker/positions
	go tool oapi-codegen \
	  -generate types,chi-server \
	  -package api \
	  -o internal/generated/api.gen.go \
	  contracts/openapi/trip-service.openapi.yaml

	$(MAKE) generate-proto

.PHONY: generate-proto
generate-proto:
	@set -e; tools_dir=$$(mktemp -d); trap 'rm -r "$$tools_dir"' EXIT; \
	go build -o "$$tools_dir/" google.golang.org/protobuf/cmd/protoc-gen-go google.golang.org/grpc/cmd/protoc-gen-go-grpc; \
	protoc -I contracts/proto \
	  --plugin=protoc-gen-go="$$tools_dir/protoc-gen-go" \
	  --plugin=protoc-gen-go-grpc="$$tools_dir/protoc-gen-go-grpc" \
	  --go_out=internal/generated --go_opt=paths=source_relative \
	  --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
	  contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
