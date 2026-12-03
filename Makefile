.PHONY: build test lint dev generate e2e

build: web/node_modules
	cd web && npm run build
	go build -o bin/projectbuilder ./cmd/projectbuilder

test: web/node_modules
	go test ./...
	cd web && npm test

lint: web/node_modules
	@unformatted=$$(gofmt -l cmd internal web/*.go); if [ -n "$$unformatted" ]; then echo "needs gofmt: $$unformatted"; exit 1; fi
	go vet ./...
	cd web && npm run typecheck && npm run lint

# Drives the whole application in the installed Chrome.
e2e: build
	cd web && npm run e2e

# Writes the API's TypeScript types. Run it after changing types.go or
# requests.go in internal/server, or an enumeration in internal/project.
generate:
	go run ./internal/server/typegen

# Runs the Go server and Vite together; open the address Vite prints.
dev: web/node_modules
	go build -o bin/projectbuilder ./cmd/projectbuilder
	@node scripts/dev.mjs

web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci
	@touch web/node_modules
