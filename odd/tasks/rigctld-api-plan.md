# Feature: rigctld API support in radio-ctrl plan

Goal: investigate the Hamlib rigctld network protocol (source + docs) and update
`docs/PLAN.md` to add full rigctld API support alongside the existing Web/WebSocket
API for the IC-910 Go server.

## Tasks

- [ ] T1 Clone Hamlib and locate rigctld sources — done (shallow clone at /tmp/hamlib-inv)
- [x] T2 Investigate rigctld wire protocol from source + docs
- [x] T3 Update docs/PLAN.md with rigctld support design + phases
- [x] T4 Report findings and open questions

## Evidence log

- 2025-09-17: Hamlib master cloned (shallow) to /tmp/hamlib-inv for protocol investigation.
- 2025-09-17: rigctld wire protocol mapped from source — daemon `tests/rigctld.c`, shared
  parser/dispatcher `tests/rigctl_parse.c` (~7,400 lines), reference client
  `rigs/dummy/netrigctl.c`, error codes + `NETRIGCTL_RET "RPRT "` in `include/hamlib/rig.h`.
  Key facts: TCP 4532, line-based LF text, every command acked with `RPRT <code>`
  (modern master; Hamlib 4.x used OK/ERR), ERP via punctuation prefix,
  handshake = `\chk_vfo` (bare 0/1) then `\dump_state` protocol-v1 fixed-position
  payload, power gating → RPRT -20 whitelist, lock mode suppresses set_mode only,
  unknown commands silent, no async push (poll-only PTT/DCD), max 128 clients,
  global per-command mutex. Streaming commands (0xb0–0xba) out of scope.
- 2025-09-17: docs/PLAN.md updated — new §1.5 protocol facts, D11 delta row,
  architecture + repo layout gains internal/rigctld, new Phase 2 (rigctld wire
  protocol) with conformance milestone vs upstream rigctld oracle, testing
  strategy extended (golden vectors, ERP matrix, live clients), risks 5–7 added.
- 2025-09-17: maintainer decisions locked into the plan:
  (1) response format defaults to modern `RPRT`, `--legacy-responses` flag emits
      Hamlib 4.x `OK`/`ERR`;
  (2) unknown commands stay silent, matching upstream;
  (3) full rigctld protocol feature parity is an UNBREAKABLE rule — password mode
      (`\password <md5>`, constant-time compare, exact upstream exemption list,
      `RPRT -19` gate) implemented like upstream `-A`, off by default; streaming
      answered `RPRT -4` (ENIMPL) = parity for a rig without audio.
- 2025-09-17: work-unit commit b26e6c4 on master — "docs(plan): add rigctld
  wire protocol support with parity rule" (maintainer approved direct-to-master).
