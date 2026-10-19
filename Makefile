# radio-ctl — build, test, and run targets.
#
# Common usage:
#   make build        # build all binaries into bin/
#   make test         # run the full suite with the race detector
#   make vet          # static checks
#   make run-fake     # run the daemon against the built-in IC-910 emulator
#   make run DEVICE=/dev/ttyUSB0 BAUD=19200
#   make run-readonly DEVICE=/dev/ttyUSB0   # observe only, nothing is written
#   make conformance  # compare against upstream Hamlib (needs rigctld/rigctl)
#   make ui           # rebuild the web console into web/dist (needs Node.js)
#   make ui-dev       # Vite dev server with hot reload, proxied to $(APIADDR)
#   make ui-test      # console unit tests (Vitest) + browser tests (Playwright)
#   make audio-check EXPECT=1000,1500   # bench-check the line-in (L = MAIN, R = SUB)
#   make clean

GO      ?= go
BIN     := bin
MODULE  := gitlab.identitylabs.mx/ai/radio-ctl

DAEMON  := $(BIN)/radio-ctl
CLIENT  := $(BIN)/rigctl-golang
LIVE    := $(BIN)/rigctl-live
GUARD   := $(BIN)/civ-guard

# Runtime knobs (override on the command line).
DEVICE  ?= /dev/ttyUSB0
BAUD    ?= 19200
RIGADDR ?= :4532
APIADDR ?= :8080

.PHONY: all build test conformance vet fmt run-fake run run-readonly live ui ui-deps ui-dev ui-test audio-check clean help

all: build

## build: compile every binary into bin/
build:
	$(GO) build -o $(DAEMON)  ./cmd/radio-ctl
	$(GO) build -o $(CLIENT)  ./cmd/rigctl-golang
	$(GO) build -o $(LIVE)    ./cmd/rigctl-live
	$(GO) build -o $(GUARD)   ./cmd/civ-guard

## test: full suite with the race detector
test:
	$(GO) test -race ./...

## conformance: upstream Hamlib oracle tests (skipped when Hamlib is not installed)
conformance:
	$(GO) test -count=1 -v -run 'Upstream|Netrigctl|Oracle|DumpState' ./internal/rigctld/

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

## run-readonly: daemon against a real radio, refusing every write
run-readonly: build
	$(DAEMON) --device $(DEVICE) --baud $(BAUD) --read-only --rigctld-addr $(RIGADDR) --api-addr $(APIADDR)

## live: open the live-control console against the running daemon
live: build
	$(LIVE) -ws ws://localhost:8080/ws -rig localhost:4532

## ui: build the web console into web/dist (embedded by `go build`)
ui: ui-deps
	cd ui && npm run build

ui-deps:
	cd ui && npm ci --no-audit --no-fund

## ui-dev: Vite dev server on :5173, proxying /api and /ws to the daemon
ui-dev: ui-deps
	cd ui && RADIO_CTL_API=http://localhost$(APIADDR) npm run dev -- --host 0.0.0.0

## ui-test: type-check, unit/component tests, then browser tests against a fake-rig daemon
ui-test: ui-deps
	cd ui && npm run check && npm test && npx playwright test

## audio-check: record the line-in and report tone/level/health per channel (EXPECT=L,R Hz; records only)
AUDIODEV ?= hw:CARD=CODEC
audio-check:
	scripts/audio-rx-check.py -D $(AUDIODEV) $(if $(EXPECT),--expect $(EXPECT))

## clean: remove built binaries
clean:
	rm -rf $(BIN)

## help: list targets
help:
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_-]+:.*##/ {printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
