# Feature: rigctl-live response framing fix

Goal: `rigctl-live` hangs every command until the read deadline because it waits
for a blank-line terminator that hamlib's rigctld protocol never sends. The
daemon responds correctly (value line + `RPRT 0`). Fix the console to stop at
the protocol terminator (`RPRT <code>` / `OK` / `ERR`), matching
`rigctl-golang` and upstream rigctl, then validate against the real radio with
hamlib's own `rigctl` client.

## Hard constraints (inherited from feature doc)

- NEVER send PTT / set_ptt to the real rig without explicit per-command approval.
  Live validation is read-only commands only (`f`, `m`, `v`, ...).
- Live reference: IC-910, Hamlib model 3044, /dev/ttyUSB0 @ 19200, CI-V addr 0x60.

## Root cause

`cmd/rigctl-live/main.go` read loop: "lines until a blank line (upstream
framing)". Upstream framing is value lines + one terminator line
(`RPRT <code>` modern, `OK`/`ERR` legacy). No blank line ever arrives → the
console blocks until the per-command deadline and prints `i/o timeout`, even
though the daemon already answered. `rigctl-golang/client.go` does it right
(isTerminator on RPRT/OK/ERR) — the live console is the only broken client.

Secondary defect: the live console help text maps commands wrong vs the
dispatch table (claims i/I=RIT, n/N=CTCSS, j/J=mem, a/A=att; actual:
j/J=RIT, z/Z=XIT, c/C=CTCSS, e/E=mem, no att command).

## Tasks

- [x] T1 Fix response read loop in cmd/rigctl-live/main.go: stop at terminator
      line (RPRT/OK/ERR); extract testable `readResponse(bufio.Reader)`.
- [x] T2 Add cmd/rigctl-live/main_test.go over net.Pipe: modern RPRT success,
      legacy OK, RPRT error, EOF-without-terminator.
- [x] T3 Fix help text command mappings to match internal/rigctld/dispatch.go.
- [x] T4 Build + full test suite (race) + vet.
- [x] T5 Live validation vs real radio: daemon on /dev/ttyUSB0, drive with
      hamlib `rigctl` (read-only only — NO PTT), and rigctl-live piped session.
- [x] T6 Work-unit commit(s) on feature/ic910-phases-1-2-3; record SHAs here.

## Evidence log

- 2026-09-29: reproduced user report — `v` → `MAIN`, `RPRT 0`, then
  `<read error: ... i/o timeout>`; same for `f` (value + RPRT 0 + timeout).
  Daemon and CI-V link are healthy; console framing is the defect.
- 2026-09-29: fixed + tested. Full suite green (`go test -race ./...`, all
  packages ok, rigctld suite 34s), `go vet` clean, gofmt clean on touched files.
- 2026-09-29: live validation vs real IC-910 (/dev/ttyUSB0 @ 19200) — hamlib
  `rigctl -r localhost:4532`: `f` → 446425000 (then 145000000 after radio VFO
  changed), `m` → FM + passband, `v` → MAIN/VFOA, `j` → 0; multi-command
  session exit=0; invalid arg → RPRT -1; raw wire = value line + `RPRT 0\n`
  (no blank lines). rigctl-live piped session: all commands answered inline,
  no timeouts. No PTT command was ever sent.
- Commit: 711f32c on feature/ic910-phases-1-2-3.
