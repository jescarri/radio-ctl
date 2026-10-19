#!/usr/bin/env bash
# Back up (read only) the EEPROM of the CI-V cable's FT232R and decode it.
#
# The FT232R has no firmware; its configuration (VID/PID, strings, power,
# signal inversion, CBUS0–4 functions) lives in its internal EEPROM. This
# script only READS it: nothing is written to the chip.
#
#   sudo scripts/ftdi-eeprom-backup.sh                 # default: serial A50285BI
#   sudo scripts/ftdi-eeprom-backup.sh -s <serial> -o <dir>
#
# Output, in ftdi-eeprom-<serial>-<timestamp>/:
#   eeprom.bin       raw image (the restore source, keep it)
#   eeprom.txt       ftdi_eeprom --verbose decode (CBUS modes, inversion bits, …)
#   eeprom.hex       hexdump of eeprom.bin
#   gpioinfo.txt     the ftdi-cbus GPIO lines as the kernel sees them
#   udev.txt         udev properties of the tty
#   SHA256SUMS
#
# libftdi detaches the kernel's ftdi_sio driver to read the EEPROM, so the
# tty disappears for a moment. Stop radio-ctl (and anything else using the
# port) first; the script re-binds ftdi_sio afterwards.
#
# Needs: ftdi-eeprom (apt install ftdi-eeprom), gpiod for gpioinfo (optional).
set -euo pipefail

SERIAL=A50285BI
VID=0x0403
PID=0x6001
OUT=""

usage() { sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }
while getopts "s:o:h" opt; do
	case $opt in
	s) SERIAL=$OPTARG ;;
	o) OUT=$OPTARG ;;
	h) usage 0 ;;
	*) usage 2 ;;
	esac
done

die() { echo "ftdi-eeprom-backup: $*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "run as root (sudo): libftdi needs raw USB access"
command -v ftdi_eeprom >/dev/null || die "ftdi_eeprom not found: sudo apt install ftdi-eeprom"

if pgrep -x radio-ctl >/dev/null || pgrep -x direwolf >/dev/null; then
	die "radio-ctl or direwolf is running; stop it first (reading detaches the serial driver)"
fi

# Find the tty and its USB interface by serial number, before detaching.
TTY=""
for t in /sys/bus/usb-serial/devices/ttyUSB*; do
	[[ -e $t ]] || continue
	dev=/dev/$(basename "$t")
	if udevadm info -q property -n "$dev" 2>/dev/null | grep -qx "ID_SERIAL_SHORT=$SERIAL"; then
		TTY=$dev
		break
	fi
done
[[ -n $TTY ]] || die "no ttyUSB with FTDI serial $SERIAL found (is the cable plugged in?)"
if command -v fuser >/dev/null && fuser "$TTY" >/dev/null 2>&1; then
	die "$TTY is open by another process: $(fuser "$TTY" 2>&1 | tr -s ' ')"
fi
# usb interface name, e.g. 1-2:1.0 (parent of the ttyUSB node in sysfs)
IFACE=$(basename "$(dirname "$(readlink -f /sys/bus/usb-serial/devices/$(basename "$TTY"))")")

STAMP=$(date +%Y%m%d-%H%M%S)
OUT=${OUT:-ftdi-eeprom-$SERIAL-$STAMP}
mkdir -p "$OUT"
OUT=$(cd "$OUT" && pwd)
echo "device:    $TTY (USB interface $IFACE, serial $SERIAL)"
echo "output:    $OUT"

udevadm info -q property -n "$TTY" >"$OUT/udev.txt" || true
if command -v gpioinfo >/dev/null; then gpioinfo >"$OUT/gpioinfo.txt" 2>&1 || true; fi

CONF=$(mktemp)
trap 'rm -f "$CONF"' EXIT
cat >"$CONF" <<EOF
vendor_id=$VID
product_id=$PID
filename="$OUT/eeprom.bin"
EOF

rebind() {
	# libftdi leaves ftdi_sio detached; give the tty back.
	if [[ ! -e $TTY ]] && [[ -e /sys/bus/usb/devices/$IFACE ]]; then
		echo "$IFACE" >/sys/bus/usb/drivers/ftdi_sio/bind 2>/dev/null || true
		sleep 1
	fi
	if [[ -e $TTY ]]; then
		echo "tty:       $TTY is back"
	else
		echo "tty:       $TTY did not come back; unplug and re-plug the cable" >&2
	fi
}
trap 'rm -f "$CONF"; rebind' EXIT

echo "reading:   ftdi_eeprom --read-eeprom (read only)…"
if ! ftdi_eeprom --verbose --device "s:$VID:$PID:$SERIAL" --read-eeprom "$CONF" >"$OUT/eeprom.txt" 2>&1; then
	cat "$OUT/eeprom.txt" >&2
	die "read failed (see above)"
fi
[[ -s $OUT/eeprom.bin ]] || die "ftdi_eeprom wrote no image; see $OUT/eeprom.txt"

od -A x -t x1z -v "$OUT/eeprom.bin" >"$OUT/eeprom.hex"
(cd "$OUT" && sha256sum eeprom.bin eeprom.txt eeprom.hex udev.txt gpioinfo.txt 2>/dev/null >SHA256SUMS)
if [[ -n ${SUDO_USER:-} ]]; then chown -R "$SUDO_USER:" "$OUT"; fi

echo
echo "── decoded (CBUS / inversion / power) ──"
grep -iE "cbus|invert|inv_|rts|dtr|cts|dsr|power|max_power|self.?powered|serial|manufacturer|product" "$OUT/eeprom.txt" || echo "(no matching fields; see $OUT/eeprom.txt)"
echo
echo "image:     $OUT/eeprom.bin ($(stat -c %s "$OUT/eeprom.bin") bytes, sha256 $(sha256sum "$OUT/eeprom.bin" | cut -c1-16)…)"
echo "Keep eeprom.bin: it is the restore point before any EEPROM change."
