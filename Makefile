.PHONY: build test lint dev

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

# Runs the Go server and Vite together; open the address Vite prints.
dev: web/node_modules
	go build -o bin/projectbuilder ./cmd/projectbuilder
	@node scripts/dev.mjs

web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci
	@touch web/node_modules
