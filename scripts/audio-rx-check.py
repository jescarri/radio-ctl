#!/usr/bin/env python3
"""Bench check of the receive audio path (hardware doc §2 tests, §8 step 2).

Records the sound card's line-in (L = MAIN, R = SUB) and reports, per
channel: the dominant tone and its level, distortion, noise, hum,
stability over time, clipping, DC offset and crosstalk from the other
channel, with a PASS/WARN/FAIL verdict.

Feed each input a different sine so the channels can be told apart, e.g.
generator CH1 1000 Hz → MAIN, CH2 1500 Hz → SUB, 0.85 V p-p (300 mV rms,
the radio's AF OUT maximum).

This tool only records; it never plays audio or touches the radio.

    scripts/audio-rx-check.py                         # record 3 s and report
    scripts/audio-rx-check.py --expect 1000,1500      # also check L/R mapping
    scripts/audio-rx-check.py --watch                 # repeat (wiggle cables)
    scripts/audio-rx-check.py --wav rx.wav            # analyse a recording
    scripts/audio-rx-check.py --json                  # machine-readable

Exit status: 0 all PASS, 1 a WARN, 2 a FAIL, 3 could not record.
Standard library only (no numpy).
"""

import argparse
import cmath
import json
import math
import struct
import subprocess
import sys
import time
import wave

RATE = 48000
NFFT = 8192           # 5.9 Hz bins at 48 kHz
LOBE = 6              # Blackman-Harris main lobe half-width, bins
SETTLE_S = 0.25       # discard the USB start-up transient
BLOCK_S = 0.1         # stability blocks
NAMES = ("L / MAIN", "R / SUB")

# Radio AF OUT (manual p. 13: 100–300 mV rms) and the UCA202/222 line-in
# full scale (2 dBV ≈ 1.26 V rms for a full-scale sine).
DEFAULT_FS_VRMS = 1.26
RADIO_MIN_VRMS, RADIO_MAX_VRMS = 0.100, 0.300


# --- capture ---------------------------------------------------------------

def record(device, seconds, channels=2):
    cmd = ["arecord", "-q", "-D", device, "-f", "S16_LE", "-r", str(RATE),
           "-c", str(channels), "-t", "raw", "-d", str(max(1, math.ceil(seconds)))]
    try:
        p = subprocess.run(cmd, capture_output=True, timeout=seconds + 10)
    except FileNotFoundError:
        sys.exit("audio-rx-check: arecord not found (sudo apt install alsa-utils)")
    if p.returncode != 0 or not p.stdout:
        msg = p.stderr.decode(errors="replace").strip() or "no data"
        print(f"audio-rx-check: arecord -D {device} failed: {msg}", file=sys.stderr)
        print("  is the device busy (radio-ctl / direwolf running)?  arecord -l lists cards", file=sys.stderr)
        sys.exit(3)
    return deinterleave(p.stdout, channels), RATE


def read_wav(path):
    with wave.open(path) as w:
        if w.getsampwidth() != 2:
            sys.exit("audio-rx-check: only 16-bit WAV files are supported")
        ch, rate = w.getnchannels(), w.getframerate()
        return deinterleave(w.readframes(w.getnframes()), ch), rate


def deinterleave(raw, channels):
    n = len(raw) // 2
    s = struct.unpack("<%dh" % n, raw[: n * 2])
    return [list(s[c::channels]) for c in range(channels)]


# --- DSP (pure Python) -----------------------------------------------------

def fft(x):
    """Iterative radix-2 FFT of a complex list (len a power of two)."""
    n = len(x)
    a = list(x)
    j = 0
    for i in range(1, n):
        bit = n >> 1
        while j & bit:
            j ^= bit
            bit >>= 1
        j |= bit
        if i < j:
            a[i], a[j] = a[j], a[i]
    size = 2
    while size <= n:
        w = cmath.exp(-2j * math.pi / size)
        half = size // 2
        for start in range(0, n, size):
            wk = 1
            for k in range(start, start + half):
                t = wk * a[k + half]
                a[k + half] = a[k] - t
                a[k] = a[k] + t
                wk *= w
        size *= 2
    return a


# 4-term Blackman-Harris: −92 dB side lobes, so a pure tone's skirts do not
# masquerade as noise when measuring SNR.
_WIN = [0.35875 - 0.48829 * math.cos(2 * math.pi * i / NFFT) + 0.14128 * math.cos(4 * math.pi * i / NFFT)
        - 0.01168 * math.cos(6 * math.pi * i / NFFT) for i in range(NFFT)]
_S2 = sum(w * w for w in _WIN)


def spectrum(x, max_frames=8):
    """Welch-averaged one-sided power spectrum, scaled so that summing bins
    gives mean-square in full-scale units (1.0 = full-scale square wave)."""
    frames = min(max_frames, len(x) // NFFT)
    if frames == 0:
        raise ValueError("recording too short")
    step = (len(x) - NFFT) // max(frames - 1, 1) if frames > 1 else 0
    acc = [0.0] * (NFFT // 2)
    for f in range(frames):
        seg = x[f * step: f * step + NFFT]
        m = sum(seg) / NFFT
        X = fft([(v - m) / 32768.0 * w for v, w in zip(seg, _WIN)])
        for k in range(NFFT // 2):
            acc[k] += abs(X[k]) ** 2
    scale = 2.0 / (NFFT * _S2 * frames)
    return [p * scale for p in acc]


def band_power(ps, k, lobe=LOBE):
    lo, hi = max(1, k - lobe), min(len(ps) - 1, k + lobe)
    return sum(ps[lo: hi + 1])


def bin_of(freq, rate):
    return int(round(freq * NFFT / rate))


def peak_freq(ps, k, rate):
    """Gaussian interpolation of the window peak (sub-bin accuracy)."""
    if 1 <= k < len(ps) - 1 and min(ps[k - 1], ps[k], ps[k + 1]) > 0:
        a, b, c = (math.log(ps[i]) for i in (k - 1, k, k + 1))
        d = a - 2 * b + c
        delta = 0.5 * (a - c) / d if d != 0 else 0.0
    else:
        delta = 0.0
    return (k + delta) * rate / NFFT


def db(p, floor=1e-14):
    """Power ratio (mean-square) to dB."""
    return 10 * math.log10(max(p, floor))


# --- analysis --------------------------------------------------------------

def analyse_channel(x, rate, fs_vrms):
    ps = spectrum(x)
    k20, k20k = bin_of(20, rate), min(bin_of(20000, rate), len(ps) - 1)
    total = sum(ps[k20:k20k + 1])

    kpk = max(range(k20, k20k + 1), key=lambda k: ps[k])
    tone_p = band_power(ps, kpk)
    f0 = peak_freq(ps, kpk, rate)

    harm_p, harms = 0.0, []
    for h in range(2, 6):
        kh = bin_of(f0 * h, rate)
        if kh + LOBE >= len(ps):
            break
        p = band_power(ps, kh)
        harm_p += p
        harms.append((h, f0 * h, db(p / tone_p) if tone_p else None))

    # hum: mains fundamentals and low harmonics, wherever they are larger
    hum_p, hum_f = 0.0, None
    for mains in (50, 60):
        p = sum(band_power(ps, bin_of(mains * h, rate), 2) for h in (1, 2, 3))
        if p > hum_p:
            hum_p, hum_f = p, mains

    resid = max(total - tone_p - harm_p, 1e-14)

    # biggest spurs that are not the tone or its harmonics
    excl = set()
    for kk in [kpk] + [bin_of(f0 * h, rate) for h in range(2, 6)]:
        excl.update(range(kk - LOBE, kk + LOBE + 1))
    cands = [k for k in range(k20 + 1, k20k) if k not in excl
             and ps[k] >= ps[k - 1] and ps[k] >= ps[k + 1]]
    cands.sort(key=lambda k: ps[k], reverse=True)
    spurs, used = [], set()
    for k in cands:
        if any(abs(k - u) <= LOBE for u in used):
            continue
        used.add(k)
        spurs.append((peak_freq(ps, k, rate), db(band_power(ps, k))))
        if len(spurs) == 3:
            break

    # time domain
    n = len(x)
    mean = sum(x) / n
    rms = math.sqrt(sum((v - mean) ** 2 for v in x) / n) / 32768.0
    peak = max(abs(v) for v in x) / 32768.0
    clipped = sum(1 for v in x if v >= 32767 or v <= -32768)
    blk = int(BLOCK_S * rate)
    blocks = [math.sqrt(sum((v - mean) ** 2 for v in x[i:i + blk]) / blk) / 32768.0
              for i in range(0, n - blk + 1, blk)]

    tone_rms = math.sqrt(tone_p)
    vrms = tone_rms / math.sqrt(0.5) * fs_vrms   # full-scale sine = fs_vrms
    return {
        "ps": ps,
        "freq_hz": f0,
        "tone_dbfs": db(tone_p),
        "tone_vrms": vrms,
        "tone_vpp": vrms * 2 * math.sqrt(2),
        "headroom_db": -db(tone_p / 0.5),        # to a full-scale sine
        "rms_dbfs": 20 * math.log10(max(rms, 1e-7)),
        "peak_dbfs": 20 * math.log10(max(peak, 1e-7)),
        "clipped": clipped,
        "dc_pct": 100 * mean / 32768.0,
        "thd_pct": 100 * math.sqrt(harm_p / tone_p) if tone_p else None,
        "harmonics": harms,
        "snr_db": db(tone_p / resid),
        "sinad_db": db(tone_p / (resid + harm_p)),
        "noise_dbfs": db(resid),
        "hum_hz": hum_f,
        "hum_db": db(hum_p / tone_p) if tone_p else None,
        "spurs": spurs,
        "level_swing_db": (20 * math.log10(max(blocks) / max(min(blocks), 1e-9))) if blocks else 0.0,
        "dropouts": sum(1 for b in blocks if b < tone_rms * 0.1),
        "blocks": len(blocks),
    }


def judge(r, expect, radio_range):
    """Return [(level, message)], level in PASS/WARN/FAIL."""
    out = []
    has_signal = r["tone_dbfs"] > -60 and r["snr_db"] > 6
    if not has_signal:
        out.append(("FAIL", "no signal (noise floor only) — check the lead, jack and generator output"))
        return out
    if expect is not None:
        if abs(r["freq_hz"] - expect) > max(5, expect * 0.01):
            out.append(("FAIL", f"expected {expect:g} Hz on this channel, got {r['freq_hz']:.1f} Hz (swapped leads?)"))
        else:
            out.append(("PASS", f"mapping: {expect:g} Hz as expected"))
    if r["clipped"] or r["peak_dbfs"] > -0.1:
        out.append(("FAIL", f"clipping ({r['clipped']} samples at full scale) — lower the input level"))
    elif r["headroom_db"] < 6:
        out.append(("WARN", f"only {r['headroom_db']:.1f} dB headroom"))
    lo, hi = radio_range
    if r["tone_vrms"] < lo * 0.5:
        out.append(("WARN", f"level {r['tone_vrms'] * 1000:.0f} mV rms is well below the radio's {lo * 1000:.0f}–{hi * 1000:.0f} mV"))
    if r["thd_pct"] is not None and r["thd_pct"] > 3:
        out.append(("FAIL", f"THD {r['thd_pct']:.2f} % — distorted (overload or a bad connection)"))
    elif r["thd_pct"] is not None and r["thd_pct"] > 1:
        out.append(("WARN", f"THD {r['thd_pct']:.2f} %"))
    if r["snr_db"] < 40:
        out.append(("WARN", f"SNR only {r['snr_db']:.1f} dB"))
    if r["hum_db"] is not None and r["hum_db"] > -50:
        out.append(("WARN", f"{r['hum_hz']} Hz hum at {r['hum_db']:.1f} dB relative to the tone — check grounding (doc §5)"))
    if r["dropouts"]:
        out.append(("FAIL", f"{r['dropouts']} dropout(s) of {r['blocks']} × {BLOCK_S * 1000:.0f} ms blocks — intermittent connection"))
    elif r["level_swing_db"] > 1.0:
        out.append(("WARN", f"level wanders {r['level_swing_db']:.1f} dB over the capture — loose plug?"))
    if abs(r["dc_pct"]) > 1:
        out.append(("WARN", f"DC offset {r['dc_pct']:.2f} % of full scale"))
    if not any(l != "PASS" for l, _ in out):
        out.append(("PASS", "signal healthy"))
    return out


def crosstalk(victim, aggressor, rate):
    """Level of the aggressor's tone leaking into victim, relative to the
    aggressor's own tone (dB; more negative is better)."""
    k = bin_of(aggressor["freq_hz"], rate)
    leak = band_power(victim["ps"], k)
    return db(leak) - aggressor["tone_dbfs"]


# --- report ----------------------------------------------------------------

RANK = {"PASS": 0, "WARN": 1, "FAIL": 2}


def run_once(args):
    if args.wav:
        chans, rate = read_wav(args.wav)
    else:
        chans, rate = record(args.device, args.seconds + SETTLE_S)
    skip = int(SETTLE_S * rate) if not args.wav else 0
    chans = [c[skip:] for c in chans]
    if len(chans) < 2:
        chans.append([0] * len(chans[0]))
    expect = args.expect or [None, None]

    res = [analyse_channel(c, rate, args.fs_vrms) for c in chans[:2]]
    signal = [r["tone_dbfs"] > -60 and r["snr_db"] > 6 for r in res]
    verdicts = [judge(r, e, (RADIO_MIN_VRMS, RADIO_MAX_VRMS)) for r, e in zip(res, expect)]

    # crosstalk only means something when both carry distinct tones
    xt = [None, None]
    if all(signal) and abs(res[0]["freq_hz"] - res[1]["freq_hz"]) > 50:
        for i in (0, 1):
            xt[i] = crosstalk(res[i], res[1 - i], rate)
            if xt[i] > -60:
                verdicts[i].append(("FAIL", f"crosstalk from the other channel {xt[i]:.1f} dB — leads shorted together?"))
            else:
                verdicts[i].append(("PASS", f"isolation {-xt[i]:.1f} dB"))
    elif all(signal):
        verdicts[0].append(("WARN", "both channels carry the same frequency: use two different tones to check mapping and isolation"))
    elif any(signal):
        i = 0 if signal[0] else 1
        xt[1 - i] = crosstalk(res[1 - i], res[i], rate)

    worst = max(RANK[l] for v in verdicts for l, _ in v)
    if args.json:
        out = []
        for i, (r, v) in enumerate(zip(res, verdicts)):
            d = {k: v_ for k, v_ in r.items() if k != "ps"}
            d.update(channel=NAMES[i], crosstalk_db=xt[i],
                     verdict=max((l for l, _ in v), key=RANK.get), findings=[m for _, m in v])
            out.append(d)
        print(json.dumps(out, indent=2))
    elif args.watch:
        line = []
        for i, r in enumerate(res):
            v = max((l for l, _ in verdicts[i]), key=RANK.get)
            if signal[i]:
                line.append(f"{NAMES[i]}: {r['freq_hz']:7.1f} Hz {r['tone_dbfs']:6.1f} dBFS "
                            f"{r['tone_vrms'] * 1000:4.0f} mVrms THD {r['thd_pct']:.2f}% {v}")
            else:
                line.append(f"{NAMES[i]}: no signal ({r['rms_dbfs']:.1f} dBFS) {v}")
        print(time.strftime("%H:%M:%S"), " | ".join(line), flush=True)
    else:
        print_report(res, verdicts, xt, signal, rate, args)
    return worst


def print_report(res, verdicts, xt, signal, rate, args):
    src = args.wav or f"{args.device}, {args.seconds:g} s @ {rate} Hz"
    print(f"Receive-path check — {src}")
    print(f"(volts assume a {args.fs_vrms:g} V rms full-scale sine; radio AF OUT is "
          f"{RADIO_MIN_VRMS * 1000:.0f}–{RADIO_MAX_VRMS * 1000:.0f} mV rms)\n")
    for i, r in enumerate(res):
        print(f"── {NAMES[i]} " + "─" * (60 - len(NAMES[i])))
        if signal[i]:
            print(f"  tone        {r['freq_hz']:9.2f} Hz")
            print(f"  level       {r['tone_dbfs']:6.1f} dBFS  ≈ {r['tone_vrms'] * 1000:.0f} mV rms / "
                  f"{r['tone_vpp']:.2f} V p-p   headroom {r['headroom_db']:.1f} dB")
            print(f"  peak        {r['peak_dbfs']:6.1f} dBFS   clipped samples {r['clipped']}   DC {r['dc_pct']:+.3f} %")
            hs = ", ".join(f"H{h} {d:.1f} dB" for h, _, d in r["harmonics"] if d is not None)
            print(f"  THD         {r['thd_pct']:.3f} %   ({hs})")
            print(f"  SNR         {r['snr_db']:.1f} dB   SINAD {r['sinad_db']:.1f} dB   noise {r['noise_dbfs']:.1f} dBFS")
            print(f"  hum         {r['hum_hz']} Hz family {r['hum_db']:.1f} dB rel. tone")
            print(f"  stability   swing {r['level_swing_db']:.2f} dB over {r['blocks']} blocks, dropouts {r['dropouts']}")
        else:
            print(f"  no tone: RMS {r['rms_dbfs']:.1f} dBFS, peak {r['peak_dbfs']:.1f} dBFS")
        if r["spurs"]:
            print("  spurs       " + ", ".join(f"{f:.0f} Hz {d:.1f} dBFS" for f, d in r["spurs"]))
        if xt[i] is not None:
            print(f"  crosstalk   {xt[i]:.1f} dB (other channel's tone leaking in)")
        for level, msg in verdicts[i]:
            print(f"  [{level}] {msg}")
        print()
    worst = max(RANK[l] for v in verdicts for l, _ in v)
    print("OVERALL:", ["PASS", "WARN", "FAIL"][worst])


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0],
                                 formatter_class=argparse.RawDescriptionHelpFormatter,
                                 epilog=__doc__.split("\n\n", 1)[1])
    ap.add_argument("-D", "--device", default="hw:CARD=CODEC", help="ALSA capture device (default %(default)s)")
    ap.add_argument("-d", "--seconds", type=float, default=3, help="capture length (default %(default)s s)")
    ap.add_argument("--wav", help="analyse this 16-bit WAV instead of recording")
    ap.add_argument("--expect", help="expected tones L,R in Hz, e.g. 1000,1500")
    ap.add_argument("--fs-vrms", type=float, default=DEFAULT_FS_VRMS,
                    help="line-in full-scale sine in V rms, for the volt readings (default %(default)s)")
    ap.add_argument("--watch", action="store_true", help="repeat until Ctrl-C, one line per capture")
    ap.add_argument("--json", action="store_true", help="JSON output")
    args = ap.parse_args()
    if args.expect:
        try:
            args.expect = [float(v) for v in args.expect.split(",")]
            assert len(args.expect) == 2
        except (ValueError, AssertionError):
            ap.error("--expect takes two frequencies: L,R (e.g. 1000,1500)")
    if args.watch:
        args.seconds = min(args.seconds, 1.5)
        worst = 0
        try:
            while True:
                worst = max(worst, run_once(args))
        except KeyboardInterrupt:
            print()
        sys.exit(worst)
    sys.exit(run_once(args))


if __name__ == "__main__":
    main()
