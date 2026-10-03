package audio

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yobert/alsa"
)

// DeviceSpec is a parsed ALSA "hw:" name. Accepted spellings:
//
//	hw:CARD=CODEC,DEV=0   hw:CODEC   hw:CODEC,0   hw:1,0   hw:Loopback,1,0
//
// Only direct hardware devices are supported (radio-ctl wants exclusive,
// unconverted access; plughw/dmix belong to the exec backend).
type DeviceSpec struct {
	Card      string // name (CODEC, Loopback) or number
	Device    int
	Subdevice int
}

// ParseDeviceSpec parses an ALSA hw device name.
func ParseDeviceSpec(s string) (DeviceSpec, error) {
	rest, ok := strings.CutPrefix(s, "hw:")
	if !ok || rest == "" {
		return DeviceSpec{}, fmt.Errorf("audio: %q: only hw:CARD[,DEV[,SUBDEV]] devices are supported by the alsa backend", s)
	}
	var d DeviceSpec
	for i, part := range strings.Split(rest, ",") {
		key, val, kv := strings.Cut(part, "=")
		if !kv {
			val = key
			switch i {
			case 0:
				key = "CARD"
			case 1:
				key = "DEV"
			case 2:
				key = "SUBDEV"
			default:
				return DeviceSpec{}, fmt.Errorf("audio: %q: too many fields", s)
			}
		}
		switch strings.ToUpper(key) {
		case "CARD":
			d.Card = val
		case "DEV":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return DeviceSpec{}, fmt.Errorf("audio: %q: bad DEV", s)
			}
			d.Device = n
		case "SUBDEV":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return DeviceSpec{}, fmt.Errorf("audio: %q: bad SUBDEV", s)
			}
			d.Subdevice = n
		default:
			return DeviceSpec{}, fmt.Errorf("audio: %q: unknown field %s", s, key)
		}
	}
	if d.Card == "" {
		return DeviceSpec{}, fmt.Errorf("audio: %q: missing card", s)
	}
	return d, nil
}

// cardNumber resolves a card name (its ALSA id, e.g. CODEC) or number.
func cardNumber(card string) (int, error) {
	if n, err := strconv.Atoi(card); err == nil {
		return n, nil
	}
	// /proc/asound/<id> is a symlink to cardN.
	target, err := os.Readlink(filepath.Join("/proc/asound", card))
	if err != nil {
		return 0, fmt.Errorf("audio: no sound card named %q (see /proc/asound/cards)", card)
	}
	n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(target), "card"))
	if err != nil {
		return 0, fmt.Errorf("audio: cannot resolve sound card %q", card)
	}
	return n, nil
}

// alsaPCM is one direction of a hw device through the pure-Go yobert/alsa
// binding (ioctls on /dev/snd/pcmC*D*, no cgo, no alsa-lib).
type alsaPCM struct {
	spec    string
	cards   []*alsa.Card
	dev     *alsa.Device
	bpf     int // bytes per frame
	bytes   []byte
	bufSize int // frames
	capture bool
	periods int
}

func openALSA(spec string, capture bool, periods int) (*alsaPCM, error) {
	ds, err := ParseDeviceSpec(spec)
	if err != nil {
		return nil, err
	}
	if ds.Subdevice != 0 {
		return nil, fmt.Errorf("audio: %s: the alsa backend opens subdevice 0 only", spec)
	}
	num, err := cardNumber(ds.Card)
	if err != nil {
		return nil, err
	}
	cards, err := alsa.OpenCards()
	if err != nil {
		alsa.CloseCards(cards)
		return nil, fmt.Errorf("audio: listing sound cards: %w", err)
	}
	p := &alsaPCM{spec: spec, cards: cards, capture: capture, periods: periods}
	for _, c := range cards {
		if c.Number != num {
			continue
		}
		devs, err := c.Devices()
		if err != nil {
			p.Close()
			return nil, fmt.Errorf("audio: %s: %w", spec, err)
		}
		for _, d := range devs {
			if d.Number == ds.Device && d.Type == alsa.PCM && d.Record == capture && d.Play == !capture {
				p.dev = d
			}
		}
	}
	if p.dev == nil {
		p.Close()
		dir := "playback"
		if capture {
			dir = "capture"
		}
		return nil, fmt.Errorf("audio: %s has no %s device", spec, dir)
	}
	if err := p.dev.Open(); err != nil {
		p.Close()
		return nil, fmt.Errorf("audio: open %s: %w (busy? another program, e.g. PipeWire, may hold the card)", spec, err)
	}
	if err := p.configure(); err != nil {
		p.Close()
		return nil, fmt.Errorf("audio: %s: %w", spec, err)
	}
	return p, nil
}

func (p *alsaPCM) configure() error {
	d := p.dev
	if _, err := d.NegotiateChannels(Channels); err != nil {
		return fmt.Errorf("stereo not supported: %w", err)
	}
	if _, err := d.NegotiateRate(Rate); err != nil {
		return fmt.Errorf("48 kHz not supported: %w", err)
	}
	if _, err := d.NegotiateFormat(alsa.S16_LE); err != nil {
		return fmt.Errorf("S16_LE not supported: %w", err)
	}
	if _, err := d.NegotiatePeriodSize(PeriodFrames); err != nil {
		return fmt.Errorf("10 ms periods not supported: %w", err)
	}
	bs, err := d.NegotiateBufferSize(PeriodFrames * p.periods)
	if err != nil {
		return fmt.Errorf("buffer size: %w", err)
	}
	if err := d.Prepare(); err != nil {
		return err
	}
	p.bufSize = bs
	p.bpf = d.BytesPerFrame()
	if p.capture {
		// yobert/alsa sets start_threshold to the whole buffer and the kernel
		// starts a capture stream only on a read at least that large, so the
		// first read is one full buffer (discarded).
		prime := make([]byte, bs*p.bpf)
		if err := d.Read(prime); err != nil {
			return fmt.Errorf("starting capture: %w", err)
		}
	}
	return nil
}

func (p *alsaPCM) Read(buf []int16) error {
	if p.dev == nil {
		return ErrClosed
	}
	n := len(buf) * 2
	if cap(p.bytes) < n {
		p.bytes = make([]byte, n)
	}
	b := p.bytes[:n]
	if err := p.dev.Read(b); err != nil {
		return fmt.Errorf("audio: read %s: %w", p.spec, err)
	}
	for i := range buf {
		buf[i] = int16(uint16(b[2*i]) | uint16(b[2*i+1])<<8)
	}
	return nil
}

func (p *alsaPCM) Write(buf []int16) error {
	if p.dev == nil {
		return ErrClosed
	}
	n := len(buf) * 2
	if cap(p.bytes) < n {
		p.bytes = make([]byte, n)
	}
	b := p.bytes[:n]
	for i, s := range buf {
		b[2*i] = byte(s)
		b[2*i+1] = byte(uint16(s) >> 8)
	}
	if err := p.dev.Write(b, len(buf)/Channels); err != nil {
		return fmt.Errorf("audio: write %s: %w", p.spec, err)
	}
	return nil
}

func (p *alsaPCM) Latency() time.Duration {
	return time.Duration(p.bufSize) * time.Second / Rate
}

func (p *alsaPCM) Close() error {
	if p.dev != nil {
		p.dev.Close()
		p.dev = nil
	}
	alsa.CloseCards(p.cards)
	p.cards = nil
	return nil
}

// OpenALSACapture opens spec for capture: stereo, 48 kHz, S16_LE, 10 ms
// periods, 8 periods of buffering.
func OpenALSACapture(spec string) (Source, error) { return openALSA(spec, true, 8) }

// OpenALSAPlayback opens spec for playback with 4 periods (40 ms) of
// buffering, the drain time the TX arbiter waits before unkeying.
func OpenALSAPlayback(spec string) (Sink, error) { return openALSA(spec, false, 4) }
