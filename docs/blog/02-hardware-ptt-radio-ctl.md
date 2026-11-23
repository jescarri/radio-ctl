# Teaching radio-ctl to key the radio with two modem lines

*Draft for blog post #2. Post #1 is the gate's hardware acceptance:
[`../hardware/rework-acceptance/results/2026-11-22/RESULTS.md`](../hardware/rework-acceptance/results/2026-11-22/RESULTS.md).
Engineering reference: [`../hardware/radio-ctl-hardware-ptt.md`](../hardware/radio-ctl-hardware-ptt.md).*

## Where we left off

Last time I built and bench-tested a small two-transistor gate. It grounds the IC-910H's
DATA PTT pin only when the USB serial cable's RTS line is asserted **and** DTR is
released. Every accidental state lands on a safe combination: port closed, port opened by
anything, process killed, cable pulled. On the scope it did what it should.

A gate nobody drives is just a nicer-looking wire, though. This post is the software
half: getting radio-ctl, my Go daemon for the IC-910H, to key through it. Then putting it
on the air, and the three bugs it shook out, only one of which was about PTT.

## Why not just CI-V?

The IC-910H happily keys on the CI-V command `1C 00 01`. The catch: keyed that way it
**ignores the audio on the rear DATA socket**. My APRS frames went out as perfectly
timed, perfectly silent carriers. The radio picks its modulation source from how it was
keyed, and only grounding DATA pin 3 selects DATA IN. Hence the gate.

## The design in one picture

```
 TNC / voice / rigctld / REST
            │
       Session.SetPTT ── --allow-transmit? ── TX arbiter interlock
            │
     hardware keyer: TIOCMBIS(RTS) / TIOCMBIC(RTS)  ──▶ gate ──▶ DATA MAIN pin 3
            │
     confirm: read CI-V 1C 00 until the radio says "PTT on" (≤250 ms) or drop the line
```

Four decisions worth calling out:

- **One choke point.** Every path that can key (the TNC, browser push-to-talk, Hamlib
  clients over rigctld, the REST API) already went through `Session.SetPTT`. Putting the
  keyer behind it meant the TX arbiter and its interlocks needed zero changes.
- **Trust, but read back.** After moving RTS, radio-ctl polls the radio's PTT status
  over CI-V (a read, never a write). If the radio doesn't agree within 250 ms, the line
  drops and the key fails loudly. A broken wire can't silently "succeed".
- **Two independent locks.** The rig layer refuses PTT without `--allow-transmit`. The
  serial port separately refuses to assert RTS unless it was opened for hardware PTT,
  which radio-ctl only does together with `--allow-transmit`.
- **Own the port.** Every open sets `TIOCEXCL` (nobody else gets in), turns on `HUPCL`
  (the kernel releases the lines if we die), and immediately releases RTS and DTR so the
  gate starts idle.

## Testing without the radio

The radio stayed unplugged until the software passed on the bench: a 5 V supply through
10 kΩ standing in for the radio's PTT pull-up, and a Siglent scope on RTS, DTR, the
transistor base and the PTT pin. The instruments were driven by `benchctl` over SCPI. A
`-tags hardware` Go test walked radio-ctl's real transport code through each state and
paused at every step so a script could grab measurements, CSV waveforms and screenshots.

| Step | PTT pin |
|---|---|
| Open without hardware PTT, try to key (refused) | 5.00 V |
| Open → key → unkey → key → close → reopen | 5.00 / **0.43** / 5.00 / **0.43** / 5.00 / 5.00 V |
| 20 open/close cycles, scope armed for any falling edge | never triggered |
| `kill -9` while keyed | 0.43 → 5.00 V |

### Bug #1: the port that wouldn't close

The first bench run failed on step 3. Reopening the port after `Close()` returned
**`EBUSY`**, from my own process.

The culprit is a Go detail worth knowing: **calling `(*os.File).Fd()` switches the file
to blocking mode.** The CI-V reader goroutine was sitting in a blocking `read(2)`, which
holds a reference to the descriptor, so `Close()` couldn't actually close the tty until
a byte arrived. With no radio attached, no byte ever came. The tty stayed open with
`TIOCEXCL` set, which locked us out. Worse, `HUPCL` (my "release the lines when we die"
safety net) can't fire on a close that never happens.

The fix: do every ioctl through `SyscallConn().Control()`, which leaves the file
non-blocking so `Close()` really closes, and clear `TIOCEXCL` on the way out regardless.
None of the unit tests had caught it. A pty doesn't behave like an FTDI with a reader
goroutine parked on it. The scope did.

## On the air

### Bug #2: a 30-second blank carrier

The first real transmission was a blank carrier that lasted until radio-ctl's 30 s
time-out pulled the plug. The cause was embarrassing: I'd typed
`--audio-playback hw:CARD=CODE`, missing the final C. There was no sound card to play the
AFSK on, so Direwolf's frame never drained and the "frame finished, unkey" step never
came.

The real bug was that radio-ctl let it happen. The TX arbiter checked that a playback
device was *configured*, not that it was *running*. Now it refuses to key at all while
the device is down. A typo should cost you an error message, not a stuck transmitter.

### It works

With the card name spelled right:

```
18:37:21 tx: granted owner=tnc kind=tnc
18:37:22 tx: released owner=tnc reason=released keyed_for=1.12s
18:37:26 direwolf: [0.4] VA7RCV-7>APY03D,ARISS,WIDE2-1::VA7RCV   :ack8
```

That last line is my handheld **acknowledging the message**: the AFSK made it out of the
DATA socket and over the air, which CI-V keying could never do. A second message got
`ack9`. Browser push-to-talk keyed and released seven times in a row, 0.3–0.9 s each.

## Bug #3: the silence that wasn't about PTT

While testing voice, browser audio would sometimes just be silent until I toggled
"Listen" off and on. It looked tied to the microphone button. It wasn't.

I reproduced it in headless Chromium with Playwright, patching
`AudioContext.createMediaStreamSource` to hang an analyser off every node the page
created. The numbers told the story. Silent sessions measured **-120 dB on both bands**,
and **both bands' nodes were fed the same `MediaStream` with two tracks in it**.

radio-ctl sends MAIN and SUB as two WebRTC tracks under one stream id, so the browser
hands the page a single stream containing both. The UI passed that stream to each band's
WebAudio node. `createMediaStreamSource` on a multi-track stream uses whichever track's
id sorts first. The ids are random UUIDs, so about half the time both "bands" played SUB,
which was squelched: silence. Every new session re-rolled the dice, which is why switching
modes seemed to trigger it.

The fix was one line: `new MediaStream([e.track])` per band. Before: 2 of 5 sessions
silent. After: 10 of 10 sessions with audio, and MAIN and SUB measurably independent.

## Takeaways

- **Put the hardware behind the existing choke point.** The arbiter, the interlocks and
  the four client surfaces came along for free.
- **Read back what you command.** The CI-V confirm costs a few milliseconds and turns
  "probably keyed" into "the radio says it's keyed".
- **Bench before air.** A 10 kΩ resistor and a scope found a file-descriptor bug that no
  unit test did, before it could matter on a real transmitter.
- **"It's the mic button" was a coincidence.** Measuring the audio instead of listening
  to it found the real cause in one run.

## Evidence

- Bench run, CSVs and screenshots: `docs/hardware/rework-acceptance/results/2026-11-22-radio-ctl/`
  (`s4-keyed.png`, `c2-crash-release-edge.png`, `openclose-armed.png`)
- Gate acceptance (post #1): `docs/hardware/rework-acceptance/results/2026-11-22/`
- Code: `internal/transport/ptt.go`, `internal/rig/ptt.go`, `ui/src/lib/audio.svelte.ts`
