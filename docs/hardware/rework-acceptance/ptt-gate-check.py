#!/usr/bin/env python3
"""Pre-radio bench check of the IC-910H PTT keying gate (RTS AND NOT DTR).

Runs on the host that has the reworked interface plugged in, with the RADIO
DISCONNECTED. It drives the CI-V cable's RTS and DTR lines in software and the
operator reads PTTP (DATA MAIN pin 3) on the scope (C4) or a DMM. See the test plan
in ./README.md and the circuit in ../ic910-ptt-correction.md section 4.2.
No function generator is used here: the scope only observes while the real FTDI
driver sets the line states.

The gate keys ONLY when RTS is asserted (pad at 0 V) AND DTR is released
(pad at 5 V). "Keyed" means Q4 (BC547, NPN) pulls PTTP to ~0 V. In every other
line state PTTP must stay high (near the emulated pull-up rail).

    PTTP pull-up (stands in for the radio's pin-3 pull-up, radio NOT connected):
        bench PSU +5 V --[ 10 kohm ]--> PTTP (DATA MAIN pin 3) --> DMM --> gate
        PSU ground == FTDI ground == DMM ground  (one node)

pyserial line sense: ser.rts/ser.dtr = True ASSERTS the line, which drives the
FT232R pad to 0 V (active-low). False releases it (pad ~5 V). So the keyed state
is  rts=True, dtr=False.

    sudo ./ptt-gate-check.py                 # guided truth-table walk (DMM)
    sudo ./ptt-gate-check.py --hold key      # park in TX state and hold (probe)
    sudo ./ptt-gate-check.py --hold idle     # park released; Ctrl-C to exit
    sudo ./ptt-gate-check.py --close-test    # key, then close port -> must unkey
    sudo ./ptt-gate-check.py --crash-test    # key, then SIGKILL self -> must unkey

--hold states: key (RTS=0,DTR=5), both (0,0), idle (5,5), dtronly (5,0).
Exit status: 0 all recorded PASS, 2 a recorded FAIL, 3 could not open the port.
Standard library + pyserial only.
"""

import argparse
import os
import signal
import sys
import time

try:
    import serial  # pyserial
except ImportError:
    sys.exit("ptt-gate-check: pyserial not found "
             "(sudo apt install python3-serial  OR  pip install pyserial)")

DEFAULT_DEVICE = "/dev/ttyUSB0"
BAUD = 19200  # CI-V rate; irrelevant to the modem lines but matches the radio port

# state -> (rts_asserted, dtr_asserted). asserted=True => pad 0 V.
STATES = {
    "key":     (True,  False),  # RTS=0  DTR=5  -> KEYS
    "both":    (True,  True),   # RTS=0  DTR=0  -> no key (any program opening the port)
    "idle":    (False, False),  # RTS=5  DTR=5  -> no key (port closed / boot)
    "dtronly": (False, True),   # RTS=5  DTR=0  -> no key
}


def pad(asserted):
    return "0 V (asserted)" if asserted else "5 V (released)"


def open_port(device):
    try:
        # exclusive=True sets TIOCEXCL so ModemManager / other opens get EBUSY.
        ser = serial.Serial(device, BAUD, exclusive=True, timeout=0)
    except (serial.SerialException, OSError) as e:
        print(f"ptt-gate-check: cannot open {device}: {e}", file=sys.stderr)
        print("  is radio-ctl / rigctld holding the port? is the cable plugged in?",
              file=sys.stderr)
        print("  apply the ModemManager ignore udev rule first (see README).",
              file=sys.stderr)
        sys.exit(3)
    return ser


def set_state(ser, name):
    rts, dtr = STATES[name]
    ser.rts = rts
    ser.dtr = dtr
    return rts, dtr


def ask_float(prompt):
    while True:
        s = input(prompt).strip().replace(",", ".")
        if s == "":
            return None
        try:
            return float(s)
        except ValueError:
            print("  enter a number in volts (e.g. 4.95 or 0.02), or blank to skip")


def walk(ser):
    print("=" * 70)
    print("PTT GATE TRUTH TABLE  -  radio DISCONNECTED, PTTP on a 5 V/10k pull-up")
    print("Read PTTP (DATA MAIN pin 3) with the DMM after each step.")
    print("Keyed  = PTTP near 0 V.   Not keyed = PTTP near the pull-up rail (~5 V).")
    print("=" * 70)

    order = ["idle", "both", "dtronly", "key"]
    results = []
    for name in order:
        rts, dtr = set_state(ser, name)
        keys = rts and not dtr
        time.sleep(0.3)  # let C2 (4.7 uF) settle
        print(f"\n--- state '{name}':  RTS {pad(rts)}   DTR {pad(dtr)}")
        print(f"    expect: {'KEYED  -> PTTP ~0 V' if keys else 'NOT keyed -> PTTP ~5 V'}")
        v = ask_float("    measured PTTP (V), blank to skip: ")
        verdict = "SKIP"
        if v is not None:
            low = v < 0.5
            ok = (low == keys)
            verdict = "PASS" if ok else "FAIL"
            if not ok:
                if keys and not low:
                    print("    !! expected a key but PTTP stayed high.")
                    print("       check: Q3/Q4 orientation, DTR actually at 5 V,")
                    print("       or EEPROM invert_rts/invert_dtr set (see README / 4.3).")
                else:
                    print("    !! PTTP went low when it must NOT. DANGER: this would key")
                    print("       the radio. Do NOT connect the radio. Re-check the gate.")
        results.append((name, keys, v, verdict))

    # park safe (idle) before leaving
    set_state(ser, "idle")

    print("\n" + "=" * 70)
    print(f"{'state':9} {'RTS':14} {'DTR':14} {'expect':10} {'PTTP':8} verdict")
    print("-" * 70)
    fails = 0
    for name, keys, v, verdict in results:
        rts, dtr = STATES[name]
        vs = "-" if v is None else f"{v:.3f}"
        exp = "KEY" if keys else "no key"
        print(f"{name:9} {pad(rts):14} {pad(dtr):14} {exp:10} {vs:8} {verdict}")
        if verdict == "FAIL":
            fails += 1
    print("=" * 70)
    if fails:
        print(f"RESULT: {fails} FAIL - gate is NOT safe to connect to the radio.")
        return 2
    if any(v is None for _, _, v, _ in results):
        print("RESULT: incomplete (some steps skipped).")
        return 0
    print("RESULT: PASS - gate keys only in the RTS=0/DTR=5 state.")
    return 0


def hold(ser, name):
    rts, dtr = set_state(ser, name)
    keys = rts and not dtr
    print(f"Holding state '{name}':  RTS {pad(rts)}   DTR {pad(dtr)}")
    print(f"  PTTP should read {'~0 V (KEYED)' if keys else '~5 V (not keyed)'}.")
    print("  Probe freely. Ctrl-C to release and exit.")
    try:
        while True:
            time.sleep(1)
    except KeyboardInterrupt:
        pass
    print("\nreleasing (idle).")
    set_state(ser, "idle")
    return 0


def close_test(ser, device):
    set_state(ser, "key")
    time.sleep(0.3)
    print("Port OPEN and KEYED (RTS=0, DTR=5). Confirm PTTP ~0 V on the DMM now.")
    input("  press Enter to CLOSE the port (simulates a clean exit)...")
    ser.close()
    print("Port CLOSED. The kernel releases both lines on close (HUPCL).")
    print("  PTTP must now read ~5 V (unkeyed). Watch the DMM.")
    print("  If it stays at 0 V, the gate would hold the radio keyed after exit - FAIL.")
    return 0


def crash_test(ser):
    set_state(ser, "key")
    time.sleep(0.3)
    print("Port OPEN and KEYED (RTS=0, DTR=5). Confirm PTTP ~0 V on the DMM now.")
    input("  press Enter to SIGKILL this process (simulates a crash)...")
    print(f"  sending SIGKILL to self (pid {os.getpid()}). PTTP must snap to ~5 V.")
    sys.stdout.flush()
    time.sleep(0.4)
    os.kill(os.getpid(), signal.SIGKILL)  # no cleanup runs; kernel still closes the fd


def main():
    ap = argparse.ArgumentParser(description="Pre-radio PTT gate bench check.")
    ap.add_argument("--device", default=DEFAULT_DEVICE,
                    help=f"serial device (default {DEFAULT_DEVICE})")
    g = ap.add_mutually_exclusive_group()
    g.add_argument("--hold", choices=sorted(STATES), help="park one line state and hold")
    g.add_argument("--close-test", action="store_true",
                   help="key, then close the port; PTTP must unkey")
    g.add_argument("--crash-test", action="store_true",
                   help="key, then SIGKILL self; PTTP must unkey")
    args = ap.parse_args()

    ser = open_port(args.device)
    # Define the idle (safe) state the moment we own the port.
    set_state(ser, "idle")
    try:
        if args.hold:
            return hold(ser, args.hold)
        if args.close_test:
            return close_test(ser, args.device)
        if args.crash_test:
            return crash_test(ser)
        return walk(ser)
    finally:
        try:
            if ser.is_open:
                set_state(ser, "idle")
                ser.close()
        except Exception:
            pass


if __name__ == "__main__":
    sys.exit(main())
