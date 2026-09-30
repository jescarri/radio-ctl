package transport

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

func frame(cmd byte, sub int, data ...byte) []byte {
	return civ.BuildFrame(DefaultAddr, civ.CTRLID, cmd, sub, data)
}

func fakeLink(t *testing.T, f *FakeRig, cfg LinkConfig) *Link {
	t.Helper()
	l := NewFakeLink(f, cfg)
	t.Cleanup(func() { l.Close() })
	return l
}

func TestLinkReadFreqWithEcho(t *testing.T) {
	l := fakeLink(t, NewFakeRig(), LinkConfig{})
	rep, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ACK || civ.FromBCD(rep.Payload) != 146_940_000 {
		t.Fatalf("got %+v", rep)
	}
}

func TestLinkNAKFrameIsNotACK(t *testing.T) {
	// Regression: the previous transport returned ack=true for the 6-byte NAK
	// frame FE FE E0 60 FA FD. The IC-910 NAKs a split read.
	l := fakeLink(t, NewFakeRig(), LinkConfig{})
	rep, err := l.Transceive(frame(civ.C_CTL_SPL, civ.SNone))
	if err != nil {
		t.Fatal(err)
	}
	if rep.ACK {
		t.Fatal("NAK frame reported as ACK")
	}
}

func TestLinkSubCommandPayload(t *testing.T) {
	l := fakeLink(t, NewFakeRig(), LinkConfig{})
	rep, err := l.Transceive(frame(civ.C_CTL_LVL, civ.S_LV_AF))
	if err != nil {
		t.Fatal(err)
	}
	// Payload keeps the echoed sub-command: 01 00 48 (AF = 48 BCD).
	if !bytes.Equal(rep.Payload, []byte{civ.S_LV_AF, 0x00, 0x48}) {
		t.Fatalf("payload % x", rep.Payload)
	}
}

func TestLinkNoEcho(t *testing.T) {
	f := NewFakeRig()
	f.Echo = false
	l := fakeLink(t, f, LinkConfig{})
	rep, err := l.Transceive(frame(civ.C_RD_MODE, civ.SNone))
	if err != nil || !bytes.Equal(rep.Payload, []byte{byte(civ.ModeFM), 1}) {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestLinkAsyncFramesRouted(t *testing.T) {
	f := NewFakeRig()
	l := fakeLink(t, f, LinkConfig{})
	got := make(chan []byte, 4)
	l.SetAsyncHandler(func(fr []byte) { got <- fr })

	f.TurnDial(145_500_000)
	select {
	case fr := <-got:
		if !civ.IsAsync(fr) || fr[4] != civ.C_SND_FREQ {
			t.Fatalf("unexpected async frame % x", fr)
		}
	case <-time.After(time.Second):
		t.Fatal("async frame not delivered")
	}
	// The broadcast must not be taken as the reply to the next read.
	rep, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone))
	if err != nil || civ.FromBCD(rep.Payload) != 145_500_000 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

// scriptedPeer answers each received frame with the bytes returned by fn.
func scriptedPeer(t *testing.T, fn func(rx []byte) []byte) (*Link, *[][]byte, *sync.Mutex) {
	t.Helper()
	ctrl, radio := net.Pipe()
	var mu sync.Mutex
	var seen [][]byte
	go func() {
		buf := make([]byte, 256)
		var cur []byte
		for {
			n, err := radio.Read(buf)
			for _, c := range buf[:n] {
				cur = append(cur, c)
				if c == civ.FI {
					mu.Lock()
					seen = append(seen, append([]byte(nil), cur...))
					mu.Unlock()
					if out := fn(cur); len(out) > 0 {
						radio.Write(out)
					}
					cur = nil
				}
			}
			if err != nil {
				return
			}
		}
	}()
	l := NewLink(ctrl, LinkConfig{Timeout: 80 * time.Millisecond, Retries: 2})
	t.Cleanup(func() { l.Close(); radio.Close() })
	return l, &seen, &mu
}

func TestLinkIgnoresForeignAndMismatchedFrames(t *testing.T) {
	l, _, _ := scriptedPeer(t, func(rx []byte) []byte {
		var out []byte
		out = append(out, rx...)                                                   // echo
		out = append(out, 0xFE, 0xFE, 0xE1, 0x60, 0x03, 0, 0, 0, 0x45, 0x01, 0xFD) // other controller
		out = append(out, 0xFE, 0xFE, 0xE0, 0x60, 0x04, 0x05, 0x01, 0xFD)          // reply to another cmd
		out = append(out, 0xFE, 0xFE, 0xE0, 0x60, 0x03, 0, 0, 0x94, 0x46, 0x01, 0xFD)
		return out
	})
	rep, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone))
	if err != nil || civ.FromBCD(rep.Payload) != 146_940_000 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestLinkSubMismatchIgnored(t *testing.T) {
	l, _, _ := scriptedPeer(t, func(rx []byte) []byte {
		return []byte{
			0xFE, 0xFE, 0xE0, 0x60, 0x14, 0x02, 0x02, 0x55, 0xFD, // RF, not AF
			0xFE, 0xFE, 0xE0, 0x60, 0x14, 0x01, 0x00, 0x48, 0xFD,
		}
	})
	rep, err := l.Transceive(frame(civ.C_CTL_LVL, civ.S_LV_AF))
	if err != nil || civ.DecodeLevel(rep.Payload[1:]) != 48 {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestLinkTimeoutRetriesThenFails(t *testing.T) {
	l, seen, mu := scriptedPeer(t, func(rx []byte) []byte { return rx }) // echo only
	_, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*seen) != 3 { // first attempt + Retries(2), like icom_transaction
		t.Fatalf("attempts = %d, want 3", len(*seen))
	}
}

func TestLinkNAKNotRetried(t *testing.T) {
	l, seen, mu := scriptedPeer(t, func(rx []byte) []byte {
		return append(append([]byte(nil), rx...), 0xFE, 0xFE, 0xE0, 0x60, 0xFA, 0xFD)
	})
	rep, err := l.Transceive(frame(civ.C_SET_FREQ, civ.SNone, 0, 0, 0, 0x45, 1))
	if err != nil || rep.ACK {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*seen) != 1 {
		t.Fatalf("NAK retried: %d attempts", len(*seen))
	}
}

func TestLinkStaleReplyDrained(t *testing.T) {
	calls := 0
	l, _, _ := scriptedPeer(t, func(rx []byte) []byte {
		calls++
		if calls == 1 {
			return nil // first command times out on every attempt
		}
		return nil
	})
	_, _ = l.Transceive(frame(civ.C_RD_MODE, civ.SNone))
	// A late reply to the timed-out read arrives now…
	l.dispatch([]byte{0xFE, 0xFE, 0xE0, 0x60, 0xFB, 0xFD})
	// …and must not satisfy the next transaction.
	_, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("stale ACK consumed as reply: err=%v", err)
	}
}

func TestLinkCollisionRetried(t *testing.T) {
	n := 0
	l, _, _ := scriptedPeer(t, func(rx []byte) []byte {
		n++
		if n == 1 {
			return []byte{0xFE, 0xFE, 0xFC} // collision garbage
		}
		return []byte{0xFE, 0xFE, 0xE0, 0x60, 0xFB, 0xFD}
	})
	rep, err := l.Transceive(frame(civ.C_SET_VFO, civ.S_VFO_MAIN))
	if err != nil || !rep.ACK {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestLinkPreambleRepair(t *testing.T) {
	l, _, _ := scriptedPeer(t, func(rx []byte) []byte {
		// Single FE preamble plus leading wake-up FEs.
		return []byte{0xFE, 0xE0, 0x60, 0x04, 0x01, 0x01, 0xFD}
	})
	rep, err := l.Transceive(frame(civ.C_RD_MODE, civ.SNone))
	if err != nil || !bytes.Equal(rep.Payload, []byte{1, 1}) {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestGuardsNeverTouchTheWire(t *testing.T) {
	f := NewFakeRig()
	l := fakeLink(t, f, LinkConfig{Guard: Chain(NoTransmitGuard)})
	ptt := frame(civ.C_CTL_PTT, civ.S_PTT, 1)
	var be *BlockedError
	if _, err := l.Transceive(ptt); !errors.As(err, &be) {
		t.Fatalf("PTT not blocked: %v", err)
	}
	if _, err := l.Transceive(frame(civ.C_SEND_CW, civ.SNone, 'C', 'Q')); !errors.As(err, &be) {
		t.Fatalf("CW not blocked: %v", err)
	}
	f.Snapshot(func(f *FakeRig) {
		for _, fr := range f.Received {
			if fr[4] == civ.C_CTL_PTT || fr[4] == civ.C_SEND_CW {
				t.Fatalf("blocked frame reached the radio: % x", fr)
			}
		}
		if f.PTT {
			t.Fatal("radio keyed")
		}
	})
	// Reading PTT state is still allowed.
	rep, err := l.Transceive(frame(civ.C_CTL_PTT, civ.S_PTT))
	if err != nil || !bytes.Equal(rep.Payload, []byte{0, 0}) {
		t.Fatalf("rep=%+v err=%v", rep, err)
	}
}

func TestReadOnlyGuard(t *testing.T) {
	f := NewFakeRig()
	l := fakeLink(t, f, LinkConfig{Guard: ReadOnlyGuard})
	if _, err := l.Transceive(frame(civ.C_SET_FREQ, civ.SNone, 0, 0, 0, 0x45, 1)); err == nil {
		t.Fatal("set freq allowed in read-only mode")
	}
	if _, err := l.Transceive(frame(civ.C_RD_FREQ, civ.SNone)); err != nil {
		t.Fatal(err)
	}
	if got := f.Current().Freq; got != 146_940_000 {
		t.Fatalf("radio state changed: %d", got)
	}
}

func TestSerialOverPTY(t *testing.T) {
	p, err := OpenPTY()
	if err != nil {
		t.Skip("no pty available:", err)
	}
	defer p.Close()
	f := NewFakeRig()
	go f.Serve(p.Master)

	s := NewSerial(p.SlavePath, 19200, LinkConfig{})
	if err := s.Open(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rep, err := s.Transceive(frame(civ.C_R_O_DUP_OFFS, civ.SNone))
	if err != nil {
		t.Fatal(err)
	}
	if got := civ.FromBCD(rep.Payload) * 100; got != 600_000 {
		t.Fatalf("offset = %d", got)
	}
}
