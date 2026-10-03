package audio

import (
	"context"
	"encoding/binary"
	"log/slog"
	"net"
	"sync/atomic"
)

// UDPForwarder sends the ungated hub audio to Direwolf (ADR-0001 §2): one
// datagram per 10 ms block, raw S16LE interleaved stereo at 48 kHz, which is
// what Direwolf's `ADEVICE UDP:<port>` with `ACHANNELS 2` and `ARATE 48000`
// reads. Loopback-only by design: lossless PCM never leaves the host.
type UDPForwarder struct {
	Addr string // host:port, e.g. 127.0.0.1:7355
	Log  *slog.Logger

	sent, errors atomic.Uint64
}

// Run forwards blocks from tap until ctx is done or the tap closes.
func (u *UDPForwarder) Run(ctx context.Context, tap *Tap) error {
	log := u.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	conn, err := net.Dial("udp", u.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer tap.Close()
	buf := make([]byte, BlockSamples*2)
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-tap.C():
			if !ok {
				return nil
			}
			for i, s := range b.RX {
				binary.LittleEndian.PutUint16(buf[2*i:], uint16(s))
			}
			// Nobody listening yields ECONNREFUSED on the next write; that is
			// normal while Direwolf is stopped.
			if _, err := conn.Write(buf[:len(b.RX)*2]); err != nil {
				if u.errors.Add(1) == 1 {
					log.Debug("audio: direwolf UDP send failing (TNC not running?)", "addr", u.Addr, "err", err)
				}
				continue
			}
			u.sent.Add(1)
		}
	}
}

// Sent is the number of datagrams delivered to the socket.
func (u *UDPForwarder) Sent() uint64 { return u.sent.Load() }
