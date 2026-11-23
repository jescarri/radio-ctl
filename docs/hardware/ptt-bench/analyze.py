#!/usr/bin/env python3
"""Analyze PTT bench captures: extract timing, render figures."""
import csv, numpy as np, matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
from pathlib import Path

R = Path(__file__).parent / "results"

def load(test, ch):
    t, v = [], []
    with open(R / f"{test}_{ch}.csv") as f:
        for row in f:
            if row.startswith("#") or row.startswith("t,"):
                continue
            a, b = row.split(",")
            t.append(float(a)); v.append(float(b))
    return np.array(t), np.array(v)

def cross(t, v, level, rising, t_after=None):
    """first time v crosses `level` in given direction, optionally after t_after."""
    for i in range(1, len(v)):
        if t_after is not None and t[i] < t_after:
            continue
        if rising and v[i-1] < level <= v[i]:
            return t[i]
        if (not rising) and v[i-1] > level >= v[i]:
            return t[i]
    return None

def fig(test, title, xlim=None):
    chans = {"C1 RTS": ("C1", "#e45756"), "C2 DTR": ("C2", "#4c78a8"),
             "C3 Q4 base": ("C3", "#54a24b"), "C4 PTTP": ("C4", "#b279a2")}
    plt.figure(figsize=(9, 4.5))
    data = {}
    for name, (ch, col) in chans.items():
        t, v = load(test, ch)
        data[ch] = (t, v)
        plt.plot(t * 1e3, v, label=name, color=col, lw=1.1)
    plt.axhline(2.5, color="#888", ls=":", lw=0.7)
    plt.xlabel("time (ms)"); plt.ylabel("volts")
    plt.title(title); plt.legend(loc="center right", fontsize=8)
    plt.grid(alpha=0.25)
    if xlim: plt.xlim(xlim)
    plt.tight_layout()
    out = R / f"{test}.fig.png"
    plt.savefig(out, dpi=110); plt.close()
    return data, out

print("="*60)
# ---- B: turn-on delay ----
d, out = fig("B-turnon", "Test B — turn-on (debounce) delay")
t1, v1 = d["C1"]; t4, v4 = d["C4"]; t3, v3 = d["C3"]
rts_fall = cross(t1, v1, 2.5, rising=False)
pttp_fall = cross(t4, v4, 2.5, rising=False, t_after=rts_fall)
qb_thr = cross(t3, v3, 0.65, rising=True, t_after=rts_fall)
print(f"B turn-on:  RTS falls @ {rts_fall*1e3:+.3f} ms")
print(f"            PTTP falls @ {pttp_fall*1e3:+.3f} ms  -> delay = {(pttp_fall-rts_fall)*1e3:.2f} ms")
if qb_thr: print(f"            Q4 base hits 0.65V @ {(qb_thr-rts_fall)*1e3:.2f} ms after RTS")
print(f"   figure: {out.name}")

print("="*60)
# ---- C: glitch ----
d, out = fig("C-glitch", "Test C — 1 ms glitch rejection", xlim=(-3, 6))
t4, v4 = d["C4"]; t3, v3 = d["C3"]; t1, v1 = d["C1"]
# low window of the glitch
gl_lo = cross(t1, v1, 2.5, rising=False); gl_hi = cross(t1, v1, 2.5, rising=True, t_after=gl_lo)
print(f"C glitch:   RTS low width = {(gl_hi-gl_lo)*1e3:.2f} ms" if gl_hi and gl_lo else "C glitch: width n/a")
print(f"            PTTP  min = {v4.min():.3f} V   (stays high if > 4.5)")
print(f"            Q4 base max = {v3.max():.3f} V   (below ~0.65 threshold => no key)")
print(f"            keyed? {'NO' if v4.min() > 4.5 else 'YES (FAIL)'}")
print(f"   figure: {out.name}")

print("="*60)
# ---- D: tail ----
d, out = fig("D-tail", "Test D — release (TX tail)")
t1, v1 = d["C1"]; t4, v4 = d["C4"]
rts_rise = cross(t1, v1, 2.5, rising=True)
pttp_rise = cross(t4, v4, 2.5, rising=True, t_after=rts_rise)
print(f"D tail:     RTS rises @ {rts_rise*1e3:+.3f} ms")
if pttp_rise:
    print(f"            PTTP rises @ {pttp_rise*1e3:+.3f} ms  -> tail = {(pttp_rise-rts_rise)*1e3:.2f} ms")
else:
    print("            PTTP did not cross 2.5V in window")
print(f"   figure: {out.name}")
print("="*60)
