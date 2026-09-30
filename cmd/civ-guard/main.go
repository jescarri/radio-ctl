// Command civ-guard is a read-only CI-V firewall for live validation.
//
// It opens the real radio port (e.g. /dev/ttyUSB0), creates a pseudo-terminal,
// and publishes the pty's slave path as a stable symlink. Any CI-V client —
// Hamlib rigctl/rigctld, or radio-ctl itself — can then be pointed at the
// symlink instead of the real port:
//
//	civ-guard -device /dev/ttyUSB0 -baud 19200 -link /tmp/ic910-ro
//	rigctl -m 3044 -r /tmp/ic910-ro -s 19200 f
//
// Host→rig frames are forwarded ONLY when civ.IsReadOnlyFrame accepts them
// (payload-less queries). Every other frame — set freq/mode/VFO, memory ops,
// power, CW, and above all any PTT write — is never sent to the radio: the
// guard answers it locally with the loopback echo plus a NAK frame, exactly as
// a half-duplex CI-V bus would for a rejected command. Rig→host bytes (echo,
// replies, transceive broadcasts) are passed through unchanged.
//
// Every frame is logged with a direction tag so the byte-level exchange of two
// different clients can be diffed (the Hamlib-vs-radio-ctl parity check).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

func main() {
	var (
		device = flag.String("device", "/dev/ttyUSB0", "real radio serial port")
		baud   = flag.Int("baud", 19200, "radio serial baud rate")
		link   = flag.String("link", "/tmp/ic910-ro", "symlink to create for the guarded pty")
		logTo  = flag.String("log", "", "frame log file (default stderr)")
	)
	flag.Parse()
	if err := run(*device, *baud, *link, *logTo); err != nil {
		fmt.Fprintln(os.Stderr, "civ-guard:", err)
		os.Exit(1)
	}
}

type logger struct {
	mu sync.Mutex
	w  io.Writer
	t0 time.Time
}

func (l *logger) frame(tag string, b []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%8.3f %-7s % x\n", time.Since(l.t0).Seconds(), tag, b)
}

func run(device string, baud int, link, logTo string) error {
	var out io.Writer = os.Stderr
	if logTo != "" {
		f, err := os.Create(logTo)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}
	lg := &logger{w: out, t0: time.Now()}

	radio, err := openSerial(device, baud)
	if err != nil {
		return fmt.Errorf("open %s: %w", device, err)
	}
	defer radio.Close()

	pty, err := transport.OpenPTY()
	if err != nil {
		return fmt.Errorf("pty: %w", err)
	}
	defer pty.Close()
	master, slave := pty.Master, pty.SlavePath

	_ = os.Remove(link)
	if err := os.Symlink(slave, link); err != nil {
		return fmt.Errorf("symlink %s -> %s: %w", link, slave, err)
	}
	defer os.Remove(link)
	fmt.Fprintf(os.Stderr, "civ-guard: %s (%d baud) guarded at %s -> %s (read-only)\n", device, baud, link, slave)

	var wmu sync.Mutex // serializes writes to the pty master
	writeHost := func(b []byte) {
		wmu.Lock()
		_, _ = master.Write(b)
		wmu.Unlock()
	}

	errc := make(chan error, 2)

	// Rig → host: pass everything through, logging whole frames.
	go func() {
		var fr frameAssembler
		buf := make([]byte, 256)
		for {
			n, err := radio.Read(buf)
			if n > 0 {
				writeHost(buf[:n])
				for _, f := range fr.feed(buf[:n]) {
					lg.frame("RIG>", f)
				}
			}
			if err != nil {
				errc <- fmt.Errorf("radio read: %w", err)
				return
			}
		}
	}()

	// Host → rig: forward read-only frames, answer everything else locally.
	go func() {
		var fr frameAssembler
		buf := make([]byte, 256)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				for _, f := range fr.feed(buf[:n]) {
					if civ.IsReadOnlyFrame(f) {
						lg.frame("HOST>", f)
						if _, werr := radio.Write(f); werr != nil {
							errc <- fmt.Errorf("radio write: %w", werr)
							return
						}
						continue
					}
					tag := "BLOCK"
					if civ.IsPTTWrite(f) {
						tag = "BLOCK!PTT"
					}
					lg.frame(tag, f)
					// Emulate the half-duplex bus: loopback echo, then a NAK
					// frame addressed back to the controller.
					nak := []byte{civ.PR, civ.PR, 0xE0, 0x60, civ.NAK, civ.FI}
					if len(f) >= 4 {
						nak[2], nak[3] = f[3], f[2]
					}
					writeHost(append(append([]byte(nil), f...), nak...))
				}
			}
			if err != nil {
				if errors.Is(err, syscall.EIO) {
					// No process holds the slave open yet (or it just closed):
					// keep waiting for the next client.
					time.Sleep(50 * time.Millisecond)
					continue
				}
				errc <- fmt.Errorf("pty read: %w", err)
				return
			}
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case s := <-sig:
		fmt.Fprintln(os.Stderr, "civ-guard: exiting on", s)
		return nil
	case err := <-errc:
		return err
	}
}

// frameAssembler splits a byte stream into CI-V frames (FE FE … FD). Bytes
// outside a frame (noise, a lone collision byte) are dropped from the log only;
// the passthrough path forwards raw bytes independently.
type frameAssembler struct{ cur []byte }

func (a *frameAssembler) feed(b []byte) [][]byte {
	var out [][]byte
	for _, c := range b {
		if len(a.cur) == 0 && c != civ.PR {
			continue
		}
		a.cur = append(a.cur, c)
		if c == civ.FI {
			out = append(out, a.cur)
			a.cur = nil
		} else if len(a.cur) > 64 {
			a.cur = nil // runaway: resynchronize on the next preamble
		}
	}
	return out
}

func openSerial(path string, baud int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	if err := transport.ConfigureRaw(int(f.Fd()), baud); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
