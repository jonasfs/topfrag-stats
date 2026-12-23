GO ?= go
# demoinfocs v3 and v5 register the same protobuf names.
WORKER_LDFLAGS := -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore

.PHONY: all daemon worker test

all: daemon worker

daemon:
	$(GO) build -o bin/tfparserd ./cmd/tfparserd

worker:
	$(GO) build -ldflags "$(WORKER_LDFLAGS)" -o bin/tfparser-worker ./cmd/tfparser-worker

test:
	$(GO) test -ldflags "$(WORKER_LDFLAGS)" ./...
