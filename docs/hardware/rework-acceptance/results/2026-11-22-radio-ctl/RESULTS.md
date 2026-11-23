# radio-ctl hardware PTT — bench results (2026-11-22)

radio-ctl's own transport code (`internal/transport`, `--ptt rts-dtr` path) driving the
real FTDI cable into the reworked gate. Same rig as the [gate acceptance run](../2026-11-22/RESULTS.md):
**radio disconnected**, +5 V PSU through 10 kΩ on DATA MAIN pin 3, scope C1 RTS pad, C2 DTR
pad, C3 Q4 base, C4 PTTP. No CI-V frame is sent by these tests.

**Verdict: PASS.** The Go code keys only on `SetPTTLine(true)` with `HardwarePTT` enabled,
and every open, reopen, close and crash leaves PTTP high.

## Sequence (`TestHardwarePTTSequence`)

Built with `go test -c -tags hardware ./internal/transport`, run with
`RADIOCTL_HW_PTT_DEVICE=/dev/ttyUSB0` and a sync dir so the scope was read at every step.

| # | Step | RTS | DTR | Base | PTTP | Result |
|---|---|---|---|---|---|---|
| 1 | open, `HardwarePTT` off | 5.10 | 5.11 | −0.01 | 5.00 | idle |
| 2 | `SetPTTLine(true)` with `HardwarePTT` off | 5.10 | 5.11 | −0.01 | 5.00 | refused (`ErrPTTLineDisabled`) |
| 3 | open, `HardwarePTT` on | 5.10 | 5.11 | −0.01 | 5.00 | idle |
| 4 | `SetPTTLine(true)` | 0.45 | 5.34 | 1.15 | **0.427** | **keyed** |
| 5 | `SetPTTLine(false)` | 5.10 | 5.11 | −0.01 | 5.00 | unkeyed |
| 6 | `SetPTTLine(true)` | 0.45 | 5.35 | 1.15 | **0.427** | **keyed** |
| 7 | `Close()` while keyed | 5.10 | 5.11 | −0.01 | 5.00 | unkeyed |
| 8 | reopen in the same process | 5.10 | 5.11 | −0.01 | 5.00 | idle |

The keyed readings show the same ~0.43 V offset on all channels as the gate acceptance run
(note 1 there).

Files: `s<n>-<step>.png` + `s<n>-<step>_C1..C4.csv`, `measurements.txt`, `go-test-sequence.log`.

## Open/close never keys (`TestHardwarePTTOpenClose`)

20 open → check idle → close cycles with C4 armed on a falling edge at 2.5 V (normal
trigger). **The scope never triggered**: an open passes only through "both asserted" and
"both released". Files: `openclose-armed.png`, `go-test-openclose.log`.

## Crash releases the key (`TestHardwarePTTCrash`)

Keyed (PTTP 0.427 V), then the test binary `SIGKILL`ed itself (exit 137). PTTP returned to
5.00 V, with RTS and DTR released by the kernel. Files: `c1-crash-keyed.*`,
`c2-crash-release-edge.*` (C4 rising-edge trigger), `c3-after-crash.*`, `go-test-crash.log`.

## Bug found on the bench and fixed

The first run failed at step 3: reopening the port after `Close()` returned `EBUSY`.
`f.Fd()` switches an `*os.File` to blocking mode. The link's reader goroutine then stays
in `read(2)` and keeps the tty open after `Close()`, so the new `TIOCEXCL` locked out the
reopen, and `HUPCL` couldn't fire on a clean close. The fix: all ioctls go through
`SyscallConn().Control` (the file stays non-blocking, so `Close()` really closes), and
`Close()` also clears `TIOCEXCL` (`TIOCNXCL`). Covered by `TestReopenAfterClose`.
`modem.go`'s squelch reader still uses `Fd()` (its blocking `TIOCMIWAIT` needs it), and the
`TIOCNXCL` on close covers that case.

## On the radio (same day, operator, dummy load first)

`./bin/radio-ctl --device /dev/ttyUSB0 --squelch hardware --allow-transmit --ptt rts-dtr
--audio-capture hw:CARD=CODEC --audio-playback hw:CARD=CODEC`. Every grant below passed the
CI-V `1C 00` read-back confirm (a failed confirm denies the lease).

| Time | Event |
|---|---|
| 18:37:21 | APRS message from the TNC tab: `tx: granted owner=tnc` |
| 18:37:22 | `tx: released reason=released keyed_for=1.12s` |
| 18:37:26 | VA7RCV-7 acked (`ack8`): the DATA IN audio went out |
| 18:38:27–28 | Second message, keyed 1.119 s, acked (`ack9`) |
| 18:42–18:43 | Browser voice PTT: 7 key/unkey cycles, 283–945 ms, all released |

An earlier attempt (18:31:58) ran with a mistyped `--audio-playback hw:CARD=CODE`. It keyed a
blank carrier until the arbiter's 30 s TOT. Since fixed: the arbiter refuses a lease while the
playback device isn't running.
