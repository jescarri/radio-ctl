package audio

import (
	"math"
	"time"
)

// --- level meter ---------------------------------------------------------------

// Level is one channel's meter reading over a window.
type Level struct {
	RMS  float64 `json:"rms_dbfs"`  // RMS in dBFS (-120 = silence)
	Peak float64 `json:"peak_dbfs"` // highest |sample| in dBFS
	Clip bool    `json:"clip"`      // a sample hit full scale
}

const floorDB = -120

func dbfs(v float64) float64 {
	if v <= 0 {
		return floorDB
	}
	return math.Max(floorDB, 20*math.Log10(v))
}

// meter accumulates one channel.
type meter struct {
	sum  float64
	n    int
	peak int32
}

func (m *meter) add(s int16) {
	v := int32(s)
	if v < 0 {
		v = -v
	}
	if v > m.peak {
		m.peak = v
	}
	f := float64(s) / 32768
	m.sum += f * f
	m.n++
}

func (m *meter) take() Level {
	l := Level{RMS: floorDB, Peak: dbfs(float64(m.peak) / 32768), Clip: m.peak >= 32767}
	if m.n > 0 {
		l.RMS = dbfs(math.Sqrt(m.sum / float64(m.n)))
	}
	*m = meter{}
	return l
}

// --- software noise squelch ------------------------------------------------------

// biquad is a direct-form-I second-order section (RBJ cookbook).
type biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

// bandpass returns a constant-0-dB-peak band-pass at f0 with quality q.
func bandpass(f0, q float64) biquad {
	w := 2 * math.Pi * f0 / Rate
	alpha := math.Sin(w) / (2 * q)
	a0 := 1 + alpha
	return biquad{
		b0: alpha / a0, b1: 0, b2: -alpha / a0,
		a1: -2 * math.Cos(w) / a0, a2: (1 - alpha) / a0,
	}
}

func (f *biquad) step(x float64) float64 {
	y := f.b0*x + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
	f.x2, f.x1 = f.x1, x
	f.y2, f.y1 = f.y1, y
	return y
}

// SoftSquelchConfig tunes the software squelch (the fallback when the
// FTDI squelch lines are not wired, hardware doc §4).
type SoftSquelchConfig struct {
	// ThresholdDBFS: hiss energy in the 2.5–3.5 kHz band above this means
	// "no signal" (default -45 dBFS; calibrate per hardware doc §8.2).
	ThresholdDBFS float64
	// HysteresisDB below the threshold is needed to open (default 3).
	HysteresisDB float64
	// Hang keeps the gate open after the hiss returns (default 300 ms).
	Hang time.Duration
}

func (c SoftSquelchConfig) withDefaults() SoftSquelchConfig {
	if c.ThresholdDBFS == 0 {
		c.ThresholdDBFS = -45
	}
	if c.HysteresisDB <= 0 {
		c.HysteresisDB = 3
	}
	if c.Hang <= 0 {
		c.Hang = 300 * time.Millisecond
	}
	return c
}

// softSquelch measures FM discriminator hiss: an unquieted FM receiver puts
// strong noise above the voice band, a carrier quiets it. FM only; on SSB the
// gate is left open (see Gate).
type softSquelch struct {
	cfg     SoftSquelchConfig
	bp      [2]biquad // two cascaded sections: steeper skirts
	energy  float64   // smoothed mean square
	open    bool
	hangFor int // blocks of hang left
	lastDB  float64
}

func newSoftSquelch(cfg SoftSquelchConfig) *softSquelch {
	cfg = cfg.withDefaults()
	return &softSquelch{cfg: cfg, bp: [2]biquad{bandpass(3000, 3), bandpass(3000, 3)}, lastDB: floorDB}
}

// block processes one band's samples (stride Channels from off) and returns
// the squelch state.
func (s *softSquelch) block(rx []int16, off int) bool {
	var sum float64
	n := 0
	for i := off; i < len(rx); i += Channels {
		y := s.bp[1].step(s.bp[0].step(float64(rx[i]) / 32768))
		sum += y * y
		n++
	}
	if n == 0 {
		return s.open
	}
	ms := sum / float64(n)
	// ~50 ms time constant at 10 ms blocks.
	s.energy += 0.2 * (ms - s.energy)
	db := dbfs(math.Sqrt(s.energy))
	s.lastDB = db
	hangBlocks := int(s.cfg.Hang / Period)
	switch {
	case db < s.cfg.ThresholdDBFS-s.cfg.HysteresisDB:
		s.open = true
		s.hangFor = hangBlocks
	case db > s.cfg.ThresholdDBFS && s.open:
		if s.hangFor > 0 {
			s.hangFor--
		} else {
			s.open = false
		}
	case s.open:
		s.hangFor = hangBlocks
	}
	return s.open
}

// --- 48 kHz <-> 8 kHz ------------------------------------------------------------

// Ratio48to8 is the decimation factor between the hub and G.711.
const Ratio48to8 = 6

// lowpassTaps is a Blackman-windowed sinc, cutoff 3.6 kHz at 48 kHz, unity
// DC gain: the anti-alias filter for 8 kHz (and the interpolation filter).
var lowpassTaps = func() []float64 {
	const n = 95
	const fc = 3600.0 / Rate
	t := make([]float64, n)
	var sum float64
	for i := range t {
		m := float64(i - (n-1)/2)
		var v float64
		if m == 0 {
			v = 2 * fc
		} else {
			v = math.Sin(2*math.Pi*fc*m) / (math.Pi * m)
		}
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1)) + 0.08*math.Cos(4*math.Pi*float64(i)/float64(n-1))
		t[i] = v * w
		sum += t[i]
	}
	for i := range t {
		t[i] /= sum
	}
	return t
}()

func clip16(v float64) int16 {
	switch {
	case v > 32767:
		return 32767
	case v < -32768:
		return -32768
	}
	return int16(math.Round(v))
}

// Decimator turns 48 kHz mono into 8 kHz mono.
type Decimator struct {
	hist []float64
}

// Process filters in (48 kHz) and appends len(in)/6 samples at 8 kHz to out.
func (d *Decimator) Process(in []int16, out []int16) []int16 {
	taps := lowpassTaps
	if d.hist == nil {
		d.hist = make([]float64, len(taps)-1)
	}
	buf := append(d.hist[:len(taps)-1:len(taps)-1], make([]float64, len(in))...)
	for i, s := range in {
		buf[len(taps)-1+i] = float64(s)
	}
	for i := 0; i+Ratio48to8 <= len(in); i += Ratio48to8 {
		var acc float64
		base := i + Ratio48to8 - 1 // newest sample of this output: buf[base+len(taps)-1]
		for k, c := range taps {
			acc += c * buf[base+len(taps)-1-k]
		}
		out = append(out, clip16(acc))
	}
	d.hist = append(d.hist[:0], buf[len(buf)-(len(taps)-1):]...)
	return out
}

// Interpolator turns 8 kHz mono into 48 kHz mono.
type Interpolator struct {
	hist []float64 // zero-stuffed history at 48 kHz
}

// Process appends 6 output samples per input sample to out.
func (p *Interpolator) Process(in []int16, out []int16) []int16 {
	taps := lowpassTaps
	if p.hist == nil {
		p.hist = make([]float64, len(taps)-1)
	}
	n := len(in) * Ratio48to8
	buf := append(p.hist[:len(taps)-1:len(taps)-1], make([]float64, n)...)
	for i, s := range in {
		buf[len(taps)-1+i*Ratio48to8] = float64(s) * Ratio48to8
	}
	for j := 0; j < n; j++ {
		var acc float64
		for k, c := range taps {
			acc += c * buf[j+len(taps)-1-k]
		}
		out = append(out, clip16(acc))
	}
	p.hist = append(p.hist[:0], buf[len(buf)-(len(taps)-1):]...)
	return out
}

// --- G.711 µ-law (PCMU) ----------------------------------------------------------

const ulawBias = 0x84

// ULawEncode maps one linear sample to µ-law (ITU-T G.711).
func ULawEncode(s int16) byte {
	v := int(s)
	sign := 0
	if v < 0 {
		v = -v
		sign = 0x80
	}
	if v > 32635 {
		v = 32635
	}
	v += ulawBias
	exp := 7
	for mask := 0x4000; v&mask == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mant := (v >> (exp + 3)) & 0x0f
	return ^byte(sign | exp<<4 | mant)
}

// ULawDecode maps µ-law to linear.
func ULawDecode(u byte) int16 {
	u = ^u
	sign := u & 0x80
	exp := int(u>>4) & 0x07
	mant := int(u & 0x0f)
	v := ((mant << 3) + ulawBias) << exp
	v -= ulawBias
	if sign != 0 {
		return int16(-v)
	}
	return int16(v)
}

// ULawSilence is the µ-law code for zero.
const ULawSilence = 0xFF
