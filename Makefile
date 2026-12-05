-include .env
export

.PHONY: gerar test run banco

gerar:
	go tool templ generate

test:
	go vet ./...
	go test ./...
	go test -race ./...

banco:
	docker compose up -d --wait postgres

run: banco
	go run ./cmd/server
