# IC-910 commissioning record

What the maintainer's IC-910H actually answers over CI-V, established on 2026-09-29
with **read-only** traffic only: every frame went through `civ-guard`, which forwards
payload-less queries and answers anything else locally with a NAK. No write — and no
PTT — reached the radio (guard logs: 0 forwarded writes; one PTT-on attempt in an
oracle batch was stopped by the guard and never forwarded).

## Link

| Item | Value |
|---|---|
| Port | `/dev/ttyUSB0`, 19200 baud, 8N1, no handshake |
| CI-V address | 0x60 (`19 00` → `19 00 60`), controller 0xE0 |
| Bus echo | yes (every frame is looped back) |
| Mode map | standard (FM = 0x05); `--mode-quirk` not needed |
| State at probe | 146.940 MHz FM, filter 1 (15 kHz), 600 kHz offset, 88.5 Hz tone |

## Supported (answers with data or ACK)

| Query | Reply example | Meaning |
|---|---|---|
| `03` / `04` | `00 00 94 46 01` / `05 01` | frequency / mode + filter |
| `0C` | `00 60 00` | duplex offset, 3 BCD bytes × 100 Hz |
| `1B 00`, `1B 01` | `00 08 85` | repeater tone / TSQL tone (tenths of Hz, BE BCD) |
| `14 01-04 06 09-0C 0E` | `00 48` | AF RF SQL IF NR CWPITCH RFPOWER MICGAIN KEYSPD COMP (0-255, BE BCD) |
| `15 01` / `15 02` | `00` / `00 16` | squelch open / S-meter |
| `16 02 12 22 40-47 4A` | `00` | preamp AGC NB NR ANF TONE TSQL COMP VOX BK-IN AFC |
| `1A 02 03 04 06 07 08` | `01 28` / `10` / … | VOX gain, VOX delay, anti-VOX, RIT switch, satellite mode, bandscope |
| `11` | `00` | attenuator |
| `1C 00` | `00` | PTT state (read only) |

## Not supported by this radio (NAK)

| Query | Consequence in radio-ctl |
|---|---|
| `0F` split read | split is tracked from what radio-ctl set (Hamlib does the same) |
| `10` tuning-step read | rigctld `n` → `RPRT -9` like upstream; API reports the last step set |
| `12` antenna | no antenna select (rigctld `y`/`Y` → `-11`, as upstream) |
| `21 00/01/02` RIT/XIT | **RIT offset is not CAT-settable**; only the RIT switch `1A 06` (API `/api/v1/rit`) |
| `15 11/12/13/14` meters | no power/SWR/ALC/COMP readback — only S-meter and squelch |
| `1B 02` DCS | no DCS (rigctld `D`/`d` → `-11`) |
| `16 32/50/5A`, `14 05/0D/16-19` | no APF, dial lock, notch, VOX-gain-via-14, contrast/brightness over CAT |

These results are encoded in `transport.FakeRig`, so the test suite fails if code starts
relying on a command this radio does not implement.

## Upstream Hamlib findings

Running upstream `rigctld -m 3044` (Hamlib 4.6.2) side by side with radio-ctl on
identical emulated radios exposed:

- **`set_mode` clobbers VOX delay.** After every `M <mode> <width>` upstream sends
  `1A 03 <width index>`; on the IC-910 `1A 03` *is* the VOX-delay parameter (the live
  radio reads VOX delay 10 there). radio-ctl selects the filter with the IC-910's own
  `06 <mode> <filter>` byte and never touches VOX delay.
- **`L KEYSPD 25` crashed** the upstream daemon (connection dropped, process gone).
- **`rig_open` writes**: upstream selects MAIN (`07 D0`) on open even for a read-only
  session. `radio-ctl --read-only` skips that.

## Re-running the probe

```bash
make build
./bin/civ-guard -device /dev/ttyUSB0 -baud 19200 -link /tmp/ic910-ro -log guard.log &
./bin/radio-ctl --device /tmp/ic910-ro --read-only --rigctld-addr 127.0.0.1:4532 &
rigctl -m 2 -r 127.0.0.1:4532 f m o c l STRENGTH u TSQL     # get commands only
grep -c BLOCK guard.log                                      # expect 0
```
