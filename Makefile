BINARY := shorterbe

.PHONY: build test cover lint fmt run deploy token clean

build:
	CGO_ENABLED=0 go build -trimpath -o $(BINARY) .

# No -race here: it needs a C toolchain that this machine does not have. CI runs
# the race detector on every push.
test:
	go test -count=1 ./...

cover:
	go test -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

# `golangci-lint run` reports linters only; the formatters configured in
# .golangci.yml need their own pass.
lint:
	golangci-lint run ./...
	golangci-lint fmt --diff ./...

fmt:
	golangci-lint fmt ./...

# Requires TOKENS in the environment; `make token` mints a suitable value.
run: build
	./$(BINARY)

# Releases go out by pushing a tag, which CI builds and deploys. This is the
# manual path for when that is not available.
deploy:
	fly deploy

token:
	@openssl rand -hex 16

clean:
	rm -f $(BINARY) coverage.out
