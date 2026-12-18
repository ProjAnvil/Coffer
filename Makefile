.PHONY: build test cover cover-html cover-check cover-func e2e clean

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

clean:
	rm -f coverage.out coverage.html
