# Feature: Hamlib parity audit, API completion, presets, tests

Goal: verify the CI-V send/receive path and the rigctld surface against Hamlib, fix
every divergence, complete the modern API (REST + WS + console), add repeater/satellite
presets, and cover it all with unit, integration and conformance tests.

## Hard constraints

- Live radio (/dev/ttyUSB0): READ-ONLY, through `civ-guard`. **Never PTT.**
- Parity target: Hamlib master (verified with installed Hamlib 4.6.2 as the oracle).

## Findings (before)

Transport: NAK frames (`FE FE E0 60 FA FD`) read as ACK; no reply matching (cmd/sub/
address); radio broadcasts consumed as replies and never routed to the event bus;
writes never retried; stale replies not drained.

Rig encodings: levels sent as 1 raw byte (Hamlib: 2 BCD); memory channel raw byte;
repeater offset 5-byte Hz (Hamlib: 3 BCD × 100 Hz); tuning step raw Hz (Hamlib: code
table); every sub-command read returned the echoed sub-command as the value (DCD,
meters, funcs, levels, tones); per-VFO get/set ignored the VFO; CTCSS set wrote both
tones; RIT via 0x21 (radio NAKs it).

rigctld: `RPRT 0` after successful gets (desyncs netrigctl/WSJT-X/fldigi); get_mode on
one line; decimal frequencies rejected; ERP header/keys wrong; VFO names `MAIN`/`A`;
CTCSS in Hz not tenths; lock mode → -22 instead of silent OK; dump_state wrong
(freq format, VFO mask, TX power, mode masks, has_*_ant, gran lines); invented
`--legacy-responses`.

API: no levels/funcs/split/repeater/VFO/tuning/AGC endpoints; meter poller polled
meters the radio lacks; no presets; WS read-only; no UI.

## Evidence (after)

- [x] Live probe via civ-guard: docs/COMMISSIONING.md; 0 writes forwarded.
- [x] Golden transcript from upstream rigctld on the live radio replayed byte-for-byte
      (`TestOracleLiveTranscript`, 51 commands) and `\dump_state` byte-identical.
- [x] Upstream `rigctld -m 3044` vs radio-ctl on twin emulators: 82 commands, identical
      responses and CI-V writes except documented deviations (`TestUpstreamConformance`).
- [x] Hamlib `rigctl -m 2` against radio-ctl (`TestNetrigctlClient`).
- [x] radio-ctl `--read-only` on the live radio through civ-guard: all gets match
      Hamlib's own IC-910 backend; guard log 0 BLOCK lines.
- [x] `go vet ./...` clean, `go test -race ./...` green.
