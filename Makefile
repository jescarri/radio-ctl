# radio-ctl — build, test, and run targets.
#
# Common usage:
#   make build        # build all binaries into bin/
#   make test         # run the full suite with the race detector
#   make vet          # static checks
#   make run-fake     # run the daemon against the built-in IC-910 emulator
#   make run DEVICE=/dev/ttyUSB0 BAUD=19200
#   make clean

GO      ?= go
BIN     := bin
MODULE  := gitlab.identitylabs.mx/ai/radio-ctl

DAEMON  := $(BIN)/radio-ctl
CLIENT  := $(BIN)/rigctl-golang
LIVE    := $(BIN)/rigctl-live

# Runtime knobs (override on the command line).
DEVICE  ?= /dev/ttyUSB0
BAUD    ?= 19200
RIGADDR ?= :4532
APIADDR ?= :8080

.PHONY: all build test vet fmt run-fake run live clean help

all: build

## build: compile every binary into bin/
build:
	$(GO) build -o $(DAEMON)  ./cmd/radio-ctl
	$(GO) build -o $(CLIENT)  ./cmd/rigctl-golang
	$(GO) build -o $(LIVE)    ./cmd/rigctl-live

## test: full suite with the race detector
test:
	$(GO) test -race ./...

## vet: static analysis
vet:
	$(GO) vet ./...

## fmt: gofmt everything (idempotent)
fmt:
	gofmt -w cmd internal

## run-fake: daemon against the built-in emulator (no radio needed)
run-fake: build
	$(DAEMON) --fake-rig --rigctld-addr $(RIGADDR) --api-addr $(APIADDR)

## run: daemon against a real radio (set DEVICE, optionally BAUD)
run: build
	$(DAEMON) --device $(DEVICE) --baud $(BAUD) --rigctld-addr $(RIGADDR) --api-addr $(APIADDR)

## live: open the live-control console against the running daemon
live: build
	$(LIVE) -ws ws://localhost:8080/ws -rig localhost:4532

## clean: remove built binaries
clean:
	rm -rf $(BIN)

## help: list targets
help:
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_-]+:.*##/ {printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
