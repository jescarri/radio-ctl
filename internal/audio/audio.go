// Package audio is radio-ctl's audio hub (ADR-0002). radio-ctl owns the
// UCA202/222 sound card: it captures both receivers (L = MAIN, R = SUB) at
// 48 kHz and fans every 10 ms block out to
//
//   - Direwolf, as lossless S16LE stereo PCM over UDP (ADR-0001);
//   - the browser (WebRTC), one track per band behind a squelch gate;
//   - the recorder tap (ADR-0003), ungated, with the TX audio alongside;
//   - the level meter.
//
// The transmit side is a Player that feeds Line-Out L from exactly one source
// at a time (browser voice or the Direwolf loopback), chosen by the TX
// arbiter (internal/txarb). It is an arbiter, not a mixer: two sources are
// never summed.
//
// Real-time rules: the capture and playback loops never block on a consumer,
// a lock held by the CI-V layer, or the disk. Every consumer reads from its
// own bounded Ring; a slow consumer loses blocks (counted), never the card.
package audio

import (
	"errors"
	"time"
)

// Stream format of the hub. The card runs at exactly this; nothing resamples
// on the hub path.
const (
	Rate         = 48000
	Channels     = 2
	PeriodFrames = Rate / 100 // one block = 10 ms
	Period       = 10 * time.Millisecond
	// BlockSamples is the interleaved sample count of one stereo block.
	BlockSamples = PeriodFrames * Channels
)

// Band indexes the two receivers; it is also the capture channel.
type Band int

const (
	Main Band = 0 // left input, DATA (MAIN) pin 5
	Sub  Band = 1 // right input, DATA (SUB) pin 5
)

// Bands lists both receivers in channel order.
var Bands = [2]Band{Main, Sub}

func (b Band) String() string {
	if b == Sub {
		return "sub"
	}
	return "main"
}

// VFO is the band's Hamlib receiver name, as the rig bus uses it.
func (b Band) VFO() string {
	if b == Sub {
		return "Sub"
	}
	return "Main"
}

// ParseBand accepts main/sub in any case (and the Hamlib names).
func ParseBand(s string) (Band, bool) {
	switch s {
	case "main", "Main", "MAIN":
		return Main, true
	case "sub", "Sub", "SUB":
		return Sub, true
	}
	return 0, false
}

// Block is one 10 ms period as seen by the hub.
type Block struct {
	// Seq counts captured periods from hub start; gaps mean a consumer
	// dropped blocks.
	Seq uint64
	// T is the capture time of the block's first sample (approximate: the
	// time the read returned minus one period).
	T time.Time
	// RX is interleaved stereo: RX[2i] = MAIN, RX[2i+1] = SUB. Always
	// ungated, straight from the card.
	RX []int16
	// TX is the mono audio the Player sent to DATA IN during the most recent
	// playback period (zeros when unkeyed). Only filled for recorder taps.
	TX []int16
	// Open is the squelch gate per band at capture time (see Gate).
	Open [2]bool
}

// Source is a capture device delivering interleaved stereo S16 at Rate.
type Source interface {
	// Read fills buf (a multiple of Channels samples) and blocks for as long
	// as the device needs to produce it.
	Read(buf []int16) error
	Close() error
}

// Sink is a playback device accepting interleaved stereo S16 at Rate.
type Sink interface {
	// Write blocks until the device has room for buf.
	Write(buf []int16) error
	// Latency is the device-side buffering (how long a written sample takes
	// to reach the DAC); the Player waits this long when draining.
	Latency() time.Duration
	Close() error
}

// ErrClosed is returned by devices after Close.
var ErrClosed = errors.New("audio: device closed")
