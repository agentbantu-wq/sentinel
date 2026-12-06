GO := go
PKG := ./...
BINARY := sentinel

.PHONY: all build test vet fmt clean run e2e

all: vet test build

build:
	$(GO) build -o $(BINARY) ./cmd/sentinel

test:
	$(GO) test $(PKG) -count=1

# e2e runs the full HTTP golden path (webhook -> page -> ack -> resolve).
e2e:
	$(GO) test ./internal/httpapi -run TestEndToEndAlertToResolve -count=1 -v

vet:
	$(GO) vet $(PKG)

fmt:
	gofmt -w cmd internal

clean:
	rm -f $(BINARY)

# run starts the server with the in-memory store (dev default).
run: build
	./$(BINARY)
