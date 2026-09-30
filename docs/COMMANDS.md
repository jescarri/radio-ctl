# rigctld commands → IC-910 CI-V

What each rigctld command sends to the radio and what it prints. Frames are
`FE FE 60 E0 <cmd> [sub] [data] FD`; the radio answers `FB` (ACK), `FA` (NAK →
`RPRT -9`) or a data frame. Encodings are Hamlib's icom backend (`rigs/icom/icom.c`,
`ic910.c`) and were verified against upstream `rigctld -m 3044` (see
`internal/rigctld/hamlib_conformance_test.go`) and the live radio
([COMMISSIONING.md](COMMISSIONING.md)).

## Framing rules (as upstream)

- Set commands and failures end with `RPRT <code>`; **successful get commands print
  only their values** (no `RPRT 0`). Clients that need a terminator use the Extended
  Response Protocol: prefix `+` (records on lines) or `;` / `|` (one line), which always
  ends with `RPRT`.
- Arguments are whitespace-separated tokens and may continue on the next line; several
  commands may share one line (`F 145000000 f`). Frequencies accept decimals
  (`145000000.000000`, as netrigctl sends).
- `#` comments and unknown commands are silent. `q` answers `RPRT 0` and closes.
- VFO mode (`--vfo`, rigctld `-o`): every rig command takes a VFO token after the
  command; `\set_vfo_opt 0|1` toggles it per connection; `\chk_vfo` reports it.
- **VFO names** (Hamlib `vfo_fixup` for rigs with both A/B and Main/Sub): `Main` = VFO A
  and `Sub` = VFO B of the selected band *unless satellite mode is on*, when they select
  the MAIN/SUB receivers. `MainA`, `SubB`, … always select band + VFO. The HTTP API
  instead always treats Main/Sub as the two receivers.

## Command table

| rigctld | CI-V sent | Output / notes |
|---|---|---|
| `F hz` / `f` | `05 <5 BCD LE>` / `03` | Hz. A set NAK'd because the other receiver holds that band is retried after `07 B0` (exchange bands), like `icom_set_freq` |
| `M mode pb` / `m` | `06 <mode> [filter]` / `04` | pb 0 omits the filter (radio default), pb < normal → `02` narrow, else `01`; `-1` keeps the filter (no-op if mode unchanged). Prints mode, then width (SSB/CW 2300, CW-N 600, FM 15000, FM-N 6000). Ignored while locked or transmitting |
| `V vfo` | `07 00/01` (A/B), `07 D0/D1` (Main/Sub), `08` (MEM) | see VFO names above |
| `v` | — | `RPRT -11` (the IC-910 cannot report its VFO) |
| `T n` / `t` | `1C 00 0n` / `1C 00` | **set refused (`-9`) unless `--allow-transmit`**; get reads the radio |
| `\get_dcd` | `15 01` | 1 = squelch open |
| `S split vfo` / `s` | Main/Sub TX: `1A 07 01` (satellite mode); A/B TX: `0F 00/01` | get is the tracked state (radio can't report split) |
| `I hz` / `i`, `X`/`x`, `K`/`k` | TX VFO select, `05`/`06`, restore | TX VFO = SUB in satellite mode, else the split TX VFO |
| `N hz` / `n` | `10 <code>` / `10` | codes 1 Hz…100 kHz (`ic910_ts_sc_list`); the radio NAKs the query → `n` is `RPRT -9` |
| `L lvl v` / `l lvl` | see levels | float levels `0.0-1.0` (×255, truncated), ints as below |
| `U func n` / `u func` | see functions | |
| `R +/-/0` | `0F 12 / 11 / 10` | get `r` → `-11` (not readable) |
| `O hz` / `o` | `0D <3 BCD LE of hz/100>` / `0C` | |
| `C tenths` / `c` | `1B 00 <3 BCD BE>` | tenths of Hz (885 = 88.5 Hz); only the 50 standard tones |
| `\set_ctcss_sql` / `\get_ctcss_sql` | `1B 01 …` | tone-squelch tone |
| `D`, `d`, dcs_sql | — | `-11` (no DCS on the IC-910) |
| `E ch` / `e` | `08 <BCD ch>` (2 bytes ≥ 100) / — | get `-11` |
| `G op` | CPY `07 A0`, XCHG `07 B0`, FROM_VFO `09`, TO_VFO `0A`, MCL `0B` | |
| `g MEM n` / `g STOP n` | `08`, `0E 01` / `0E 00` | only memory scan |
| `h ch ro` | reads the current VFO (ro=1) or selects memory ch first (ro=0) | Hamlib `dump_chan` format |
| `w frame` / `W` | raw CI-V, e.g. `w \0xFE\0xFE\0x60\0xE0\0x03\0xFD` | reply printed as `\0x..` + length; PTT/CW frames refused |
| `J Z j z Y y B * b 0x89 0x8a 0x87 0x94` | — | `-11`: RIT/XIT offset, antenna, bank, reset, morse, DTMF, powerstat, voice memory are not available on the IC-910 |
| `A`/`a` | — | `-18` (deprecated) |
| `\get_powerstat` | — | `1` (rig.c default for rigs without powerstat) |
| `2`/`4` power2mW/mW2power | — | generic tables: 144 MHz 100 W, 430 MHz 75 W |

**Levels:** AF `14 01`, RF `14 02`, SQL `14 03`, IF `14 04` (raw 0-255), NR `14 06`,
CWPITCH `14 09` (300-900 Hz interpolated), RFPOWER `14 0A`, MICGAIN `14 0B`,
KEYSPD `14 0C` (Hamlib `cw_lookup`, 6-48 WPM), COMP `14 0E`, VOXGAIN `1A 02`,
ANTIVOX `1A 04`, VOXDELAY `1A 03` (1 BCD byte), ATT `11 00|20`, PREAMP `16 02 00|01`,
STRENGTH `15 02` (dB rel. S9: −60…+60), RAWSTR `15 02` (0-255).

**Functions:** NB `16 22`, COMP `16 44`, VOX `16 46` (on refused without
`--allow-transmit`), TONE `16 42`, TSQL `16 43`, FBKIN `16 47` (on = `02`, reads 1 only
for full break-in), ANF `16 41`, NR `16 40`, AFC `16 4A`, SATMODE `1A 07`, SCOPE
`1A 08`, RESUME `0E D3/D0` (set only).

**Daemon commands** (`\chk_vfo`, `\dump_state`, `\dump_caps`, `\get_vfo_info`,
`\get_rig_info`, `\get_vfo_list`, `\get_modes`, `\get_mode_bandwidths`, `\set/get_lock_mode`
(global, set_mode becomes a no-op), `\set/get_separator`, `\set/get_cache`,
`\set/get_twiddle`, `\uplink`, `\pause`, `\halt`, `\password`, `\client_version`,
`\hamlib_version`, `\get/set_conf`, `\get/set_gpio`, `\get/set_clock` (`-4`), `\test`):
same output as upstream. `\dump_state` is byte-identical to upstream's for the IC-910
(its key=value block appears once any client has run `\chk_vfo`).

## rigctld parity and deliberate deviations

radio-ctl matches upstream Hamlib (master semantics, verified against 4.6.2 output)
except where following it would be wrong for this radio or unsafe:

| Behaviour | Upstream | radio-ctl | Why |
|---|---|---|---|
| `set_mode` | also sends `1A 03 <width>` | filter byte in `06` only | on the IC-910 `1A 03` is VOX delay; upstream silently changes it |
| `M FM 15000` (width = normal) | sends filter `02` (PD_MEDIUM_3 = narrow on a 2-filter rig) | filter `01` | selects the filter that was asked for |
| `T 1`, VOX on, raw PTT/CW (`w`) | transmits | `RPRT -9`, nothing sent | transmit interlock; start with `--allow-transmit` to lift it |
| `S 1 Sub` | 4.6.2 ignores; master enables SATMODE | enables SATMODE | follows master (what Gpredict needs) |
| `FBKIN` get with semi break-in | 4.6.2: 1 | 0 | follows master (only full break-in is FBKIN) |
| unknown `\name` with args | parses the args as further commands | discards the line | `\typo T 1` must not become `set_ptt 1` |
| `set_channel` | generic emulation writes nothing useful (empty mem_caps) | `-4` | use `PUT /api/v1/memory/{ch}` |
| streaming (`0xb0`-`0xba`) | master: UDP audio | `-8` (no ERP) / `-11` | no audio over CAT on the IC-910 |
| `--legacy-responses` | does not exist upstream | removed | every Hamlib since 1.2 uses `RPRT` |
| hard I/O error | drops the client | `RPRT -6`, keeps the connection | the serial link reopens automatically |
| extra `get_freq` reads around sets, `\set_vfo_opt` blank line | present | absent | no observable effect on the radio |
