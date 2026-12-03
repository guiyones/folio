.PHONY: dev-up dev-down generate test lint conferir-nfe

# podman compose also works: make dev-up COMPOSE="podman compose"
COMPOSE ?= docker compose

FOLIO_TEST_DB_URL ?= postgres://postgres:postgres@localhost:5452/postgres?sslmode=disable
export FOLIO_TEST_DB_URL

dev-up:
	$(COMPOSE) -f zarf/compose/docker_compose.yaml up -d --wait

dev-down:
	$(COMPOSE) -f zarf/compose/docker_compose.yaml down

generate:
	go tool oapi-codegen -config internal/httpapi/oapi.yaml internal/httpapi/openapi.yaml

test: generate
	go test ./...

lint:
	go vet ./...

# make conferir-nfe XML=out/<chave>-assinada.xml
# Confere o schema e a assinatura contra o certificado que está no próprio
# XML; não confere a cadeia ICP-Brasil.
conferir-nfe:
	@test -n "$(XML)" || { echo "uso: make conferir-nfe XML=arquivo.xml"; exit 2; }
	@zarf/scripts/conferir-nfe.sh "$(XML)"
