.PHONY: build test cover cover-html cover-check cover-func e2e sdk-test sdk-e2e clean

build:
	go build ./...

test:
	go test -race ./...

# Coverage for all packages. Writes coverage.out (Go coverprofile) and coverage.html.
cover:
	go test -race -covermode=atomic -coverprofile=coverage.out -coverpkg=./... ./...
	go tool cover -func=coverage.out

cover-html: cover
	go tool cover -html=coverage.out -o coverage.html

# Enforce a minimum statement coverage. Override with: make cover-check MIN=70
MIN ?= 60
cover-check: cover
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {gsub("%","",$$3); print $$3}'); \
	echo "total coverage: $$total% (min $(MIN)%)"; \
	awk -v t="$$total" -v m="$(MIN)" 'BEGIN { exit !(t+0 >= m+0) }'

cover-func:
	go tool cover -func=coverage.out

# End-to-end against a real vault. Requires COFFER_E2E=1 and the env vars in e2e/README.md.
e2e:
	go test -tags=e2e -v -count=1 ./e2e/...

AGE_BIN := $(CURDIR)/sdks/testdata/bin

$(AGE_BIN)/age $(AGE_BIN)/age-keygen:
	mkdir -p $(AGE_BIN)
	GOBIN=$(AGE_BIN) go install filippo.io/age/cmd/age@v1.4.0
	GOBIN=$(AGE_BIN) go install filippo.io/age/cmd/age-keygen@v1.4.0

# Offline tests for every SDK. Requires Go, Node, Python 3, Rust.
sdk-test: $(AGE_BIN)/age $(AGE_BIN)/age-keygen
	cd sdks/go && go test ./...
	cd sdks/typescript && npm install --no-audit --no-fund && npm test
	cd sdks/python && COFFER_AGE_BIN=$(AGE_BIN) python3 -m unittest discover -s tests -v
	cd sdks/rust && COFFER_AGE_BIN=$(AGE_BIN) cargo test

# Also run the real-vault test in each SDK.
sdk-e2e: sdk-test
	@test -n "$(COFFER_TOKEN)" || (echo "set COFFER_TOKEN" && exit 1)
	@commit=$$(gh api repos/ProjAnvil/coffer-vault/commits/main --jq .sha); \
	COFFER_SDK_E2E=1 COFFER_SDK_COMMIT=$$commit COFFER_TOKEN=$(COFFER_TOKEN) \
		bash -c 'cd sdks/go && go test -run TestRealVault -v ./...'; \
	COFFER_SDK_E2E=1 COFFER_SDK_COMMIT=$$commit COFFER_TOKEN=$(COFFER_TOKEN) \
		bash -c 'cd sdks/typescript && node --test dist/index.test.js'; \
	COFFER_SDK_E2E=1 COFFER_SDK_COMMIT=$$commit COFFER_TOKEN=$(COFFER_TOKEN) COFFER_AGE_BIN=$(AGE_BIN) \
		bash -c 'cd sdks/python && python3 -m unittest discover -s tests -v'; \
	COFFER_SDK_E2E=1 COFFER_SDK_COMMIT=$$commit COFFER_TOKEN=$(COFFER_TOKEN) COFFER_AGE_BIN=$(AGE_BIN) \
		bash -c 'cd sdks/rust && cargo test real_vault -- --nocapture'

clean:
	rm -f coverage.out coverage.html
