.PHONY: run
run:
	$(MAKE) -C testenv up

.PHONY: ui-mock
ui-mock:
	npm --prefix ui run dev:mock

.PHONY: lint
lint: .cache/custom-gcl
	.cache/custom-gcl run

.cache/custom-gcl: .custom-gcl.yml
	golangci-lint custom

.PHONY: gen
gen:
	go run -mod=mod github.com/ogen-go/ogen/cmd/ogen@v1.20.1 --config ./ogen.yml --target ./internal/entrypoints/webserver/generated --clean ./api/api-server.yaml
	go generate ./...

.PHONY: test
test:
	go test ./...

.PHONY: check
check: lint test test-compatibility cli

.PHONY: cli
cli:
	go run ./cmd/sd/main.go lint ./testenv/swarm-deploy.yaml
	go run ./cmd/sd/main.go lint ./testenv/swarm-deploy.assistant.yaml

.PHONY: test-compatibility
test-compatibility:
	go -C tools/compatibility test ./...
