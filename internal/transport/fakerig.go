package transport

import (
	"io"
	"net"
	"sync"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// FakeRig is a byte-accurate IC-910H emulator. It speaks real CI-V frames on a
// byte stream (Serve) — including the half-duplex loopback echo — so the whole
// transport, rig and protocol stack can be tested without hardware, and so
// upstream Hamlib can be run against it over a pty as a conformance oracle.
//
// Its command coverage and reply shapes were taken from a read-only probe of a
// real IC-910H (docs/COMMISSIONING.md): commands that unit NAKs (split read,
// antenna, RIT 0x21, SWR/ALC/COMP meters, DCS, APF, notch, …) are NAK'd here
// too, so tests cannot pass on features the radio does not have.
type FakeRig struct {
	mu sync.Mutex

	Addr byte // CI-V address (default 0x60)
	Echo bool // emit the loopback echo of every received frame (real bus: true)

	Bands   [2]Band // [0] = MAIN band, [1] = SUB band
	CurBand int     // 0 = MAIN selected, 1 = SUB selected
	MemMode bool    // memory mode selected (C_SET_MEM with no data)
	MemCh   int     // selected memory channel
	Mem     map[int]VFOState

	Split     bool
	SatMode   bool
	BandScope bool
	RITSelect byte // 1A 06: 0=off, 1=on, 2=sub dial

	Levels map[byte]int  // C_CTL_LVL sub -> 0..255
	Funcs  map[byte]byte // C_CTL_FUNC sub -> data byte
	Params map[byte]int  // C_CTL_MEM sub (02 voxgain, 03 voxdelay, 04 antivox)
	Att    byte          // attenuator dB (BCD on the wire: 0x00 / 0x20)
	TS     byte          // tuning-step code (write-only on the real unit)

	SMeter      int  // raw 0..255
	SquelchOpen bool // 15 01
	PTT         bool

	// CW holds text received via C_SEND_CW (the emulator never transmits).
	CW []string
	// Received logs every frame the emulator was sent, in order.
	Received [][]byte

	outMu sync.Mutex
	out   io.Writer // stream to the controller while serving
}

// Band is one of the IC-910's two receivers (MAIN/SUB), each with VFO A/B and
// its own repeater settings.
type Band struct {
	VFO      [2]VFOState // [0] = VFO A, [1] = VFO B
	Cur      int         // selected VFO within the band
	Duplex   byte        // S_SPL_SIMPLEX / S_SPL_DUP_NEG / S_SPL_DUP_POS
	OffsetHz uint64
	RptrTone int // tenths of Hz (1B 00)
	TSQLTone int // tenths of Hz (1B 01)
}

// VFOState is one VFO's frequency and mode.
type VFOState struct {
	Freq   uint64
	Mode   byte // CI-V mode byte
	Filter byte // 01 normal, 02 narrow
}

// NewFakeRig returns an emulator preloaded with the state observed on the
// maintainer's radio during the read-only probe (146.940 MHz FM, -600 kHz,
// 88.5 Hz tone, front-panel level positions), echo enabled.
func NewFakeRig() *FakeRig {
	f := &FakeRig{
		Addr: DefaultAddr,
		Echo: true,
		Mem:  map[int]VFOState{},
		Levels: map[byte]int{
			civ.S_LV_AF: 48, civ.S_LV_RF: 255, civ.S_LV_SQL: 130, civ.S_LV_IF: 128,
			civ.S_LV_NR: 72, civ.S_LV_CWPITCH: 211, civ.S_LV_RFPWR: 254,
			civ.S_LV_MICGAIN: 90, civ.S_LV_KEYSPD: 67, civ.S_LV_COMP: 128,
		},
		Funcs: map[byte]byte{
			civ.S_FUNC_PAMP: 0, civ.S_FUNC_AGC: civ.D_AGC_FAST, civ.S_FUNC_NB: 0,
			civ.S_FUNC_NR: 0, civ.S_FUNC_ANF: 0, civ.S_FUNC_TONE: 0, civ.S_FUNC_TSQL: 0,
			civ.S_FUNC_COMP: 0, civ.S_FUNC_VOX: 0, civ.S_FUNC_BKIN: 1, civ.S_FUNC_AFC: 0,
		},
		Params: map[byte]int{civ.S_MEM_VOXGAIN: 128, civ.S_MEM_VOXDELAY: 10, civ.S_MEM_ANTIVOX: 128},
		SMeter: 16,
	}
	f.Bands[0] = Band{
		VFO:      [2]VFOState{{146_940_000, byte(civ.ModeFM), 1}, {145_800_000, byte(civ.ModeFM), 1}},
		Duplex:   civ.S_SPL_DUP_NEG,
		OffsetHz: 600_000,
		RptrTone: 885,
		TSQLTone: 885,
	}
	f.Bands[1] = Band{
		VFO:      [2]VFOState{{435_300_000, byte(civ.ModeUSB), 1}, {436_795_000, byte(civ.ModeFM), 1}},
		Duplex:   civ.S_SPL_SIMPLEX,
		OffsetHz: 5_000_000,
		RptrTone: 885,
		TSQLTone: 885,
	}
	return f
}

// cur returns the selected VFO of the selected band.
func (f *FakeRig) cur() *VFOState {
	b := &f.Bands[f.CurBand]
	return &b.VFO[b.Cur]
}

// Current returns a copy of the selected VFO state.
func (f *FakeRig) Current() VFOState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.cur()
}

// Snapshot runs fn with the emulator locked, for test inspection.
func (f *FakeRig) Snapshot(fn func(f *FakeRig)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// bandOf returns 0 (2 m), 1 (70 cm), 2 (23 cm) or -1 when hz is outside the
// IC-910 USA ranges (144-148, 430-450, 1240-1300 MHz).
func bandOf(hz uint64) int {
	switch {
	case hz >= 144_000_000 && hz <= 148_000_000:
		return 0
	case hz >= 430_000_000 && hz <= 450_000_000:
		return 1
	case hz >= 1_240_000_000 && hz <= 1_300_000_000:
		return 2
	}
	return -1
}

// Handle processes one controller frame and returns the radio's reply frame
// (without the echo). It is exported so tests can drive the emulator directly.
func (f *FakeRig) Handle(frame []byte) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Received = append(f.Received, append([]byte(nil), frame...))

	h, body, ok := civ.SplitFrame(frame)
	if !ok || h.To != f.Addr {
		return nil // not for us: the real radio stays silent
	}
	ack := f.reply(civ.ACK, nil)
	nak := f.reply(civ.NAK, nil)
	data := func(b ...byte) []byte { return f.reply(h.Cmd, b) }

	sub := -1
	var arg []byte
	if len(body) > 0 {
		sub = int(body[0])
		arg = body[1:]
	}

	switch h.Cmd {
	case civ.C_RD_FREQ:
		if len(body) != 0 {
			return nak
		}
		bcd, _ := civ.EncodeFreq(f.cur().Freq)
		return data(bcd...)

	case civ.C_SET_FREQ:
		if len(body) != 5 {
			return nak
		}
		hz := civ.FromBCD(body)
		nb := bandOf(hz)
		if nb < 0 {
			return nak
		}
		other := f.Bands[1-f.CurBand]
		if bandOf(other.VFO[other.Cur].Freq) == nb {
			return nak // MAIN and SUB cannot sit on the same band
		}
		f.cur().Freq = hz
		return ack

	case civ.C_RD_MODE:
		if len(body) != 0 {
			return nak
		}
		return data(f.cur().Mode, f.cur().Filter)

	case civ.C_SET_MODE:
		if sub < 0 || len(arg) > 1 {
			return nak
		}
		switch byte(sub) {
		case byte(civ.ModeLSB), byte(civ.ModeUSB), byte(civ.ModeCW), byte(civ.ModeRTTY), byte(civ.ModeFM):
		default:
			return nak
		}
		filter := byte(1)
		if len(arg) == 1 {
			if arg[0] != 1 && arg[0] != 2 {
				return nak
			}
			filter = arg[0]
		}
		f.cur().Mode, f.cur().Filter = byte(sub), filter
		return ack

	case civ.C_SET_VFO:
		if sub < 0 || len(arg) != 0 {
			return nak
		}
		b := &f.Bands[f.CurBand]
		switch byte(sub) {
		case civ.S_VFO_A:
			b.Cur, f.MemMode = 0, false
		case civ.S_VFO_B:
			b.Cur, f.MemMode = 1, false
		case civ.S_VFO_MAIN:
			f.CurBand = 0
		case civ.S_VFO_SUB:
			f.CurBand = 1
		case civ.S_VFO_XCHG:
			f.Bands[0], f.Bands[1] = f.Bands[1], f.Bands[0]
		case civ.S_VFO_BTOA:
			b.VFO[1-b.Cur] = b.VFO[b.Cur]
		default:
			return nak
		}
		return ack

	case civ.C_SET_MEM:
		switch len(body) {
		case 0:
			f.MemMode = true
		case 1, 2:
			ch := int(civ.FromBCDBE(body))
			if ch < 1 || ch > 106 {
				return nak
			}
			f.MemCh = ch
		default:
			return nak
		}
		return ack

	case civ.C_WR_MEM:
		if f.MemCh < 1 {
			return nak
		}
		f.Mem[f.MemCh] = *f.cur()
		return ack

	case civ.C_MEM2VFO:
		m, ok := f.Mem[f.MemCh]
		if !ok {
			return nak
		}
		*f.cur() = m
		f.MemMode = false
		return ack

	case civ.C_CLR_MEM:
		if f.MemMode {
			return nak // the radio refuses to clear the channel it is operating on
		}
		delete(f.Mem, f.MemCh)
		return ack

	case civ.C_R_O_DUP_OFFS:
		if len(body) != 0 {
			return nak
		}
		bcd, _ := civ.ToBCD(f.Bands[f.CurBand].OffsetHz/100, 6)
		return data(bcd...)

	case civ.C_CTL_DUP_OFFS:
		if len(body) != civ.OffsetBytesIC910 {
			return nak
		}
		f.Bands[f.CurBand].OffsetHz = civ.FromBCD(body) * 100
		return ack

	case civ.C_CTL_SCAN:
		if sub < 0 {
			return nak
		}
		switch byte(sub) {
		case civ.S_SCAN_STOP, civ.S_SCAN_START_MEM, civ.S_SCAN_PROG, civ.S_SCAN_RESUME_OFF, civ.S_SCAN_RESUME_ON:
			return ack
		}
		return nak

	case civ.C_CTL_SPL:
		if sub < 0 {
			return nak // the IC-910 cannot report split/duplex state
		}
		switch byte(sub) {
		case civ.S_SPL_OFF:
			f.Split = false
		case civ.S_SPL_ON:
			f.Split = true
		case civ.S_SPL_SIMPLEX, civ.S_SPL_DUP_NEG, civ.S_SPL_DUP_POS:
			f.Bands[f.CurBand].Duplex = byte(sub)
		default:
			return nak
		}
		return ack

	case civ.C_SET_TS:
		if sub < 0 || len(arg) != 0 {
			return nak // tuning step is write-only on the IC-910
		}
		for _, ts := range civ.TuningStepsIC910 {
			if ts.Code == byte(sub) {
				f.TS = byte(sub)
				return ack
			}
		}
		return nak

	case civ.C_CTL_ATT:
		if len(body) == 0 {
			return data(f.Att)
		}
		if len(arg) != 0 || (body[0] != 0x00 && body[0] != 0x20) {
			return nak
		}
		f.Att = body[0]
		return ack

	case civ.C_CTL_LVL:
		if sub < 0 {
			return nak
		}
		v, ok := f.Levels[byte(sub)]
		if !ok {
			return nak
		}
		if len(arg) == 0 {
			bcd, _ := civ.EncodeLevel(v)
			return data(append([]byte{byte(sub)}, bcd...)...)
		}
		if len(arg) != 2 || civ.DecodeLevel(arg) > 255 {
			return nak
		}
		f.Levels[byte(sub)] = civ.DecodeLevel(arg)
		return ack

	case civ.C_RD_SQSM:
		switch {
		case sub == civ.S_METER_SQL && len(arg) == 0:
			if f.SquelchOpen {
				return data(byte(sub), 1)
			}
			return data(byte(sub), 0)
		case sub == civ.S_METER_SML && len(arg) == 0:
			bcd, _ := civ.EncodeLevel(f.SMeter)
			return data(append([]byte{byte(sub)}, bcd...)...)
		}
		return nak

	case civ.C_CTL_FUNC:
		if sub < 0 {
			return nak
		}
		v, ok := f.Funcs[byte(sub)]
		if !ok {
			return nak
		}
		if len(arg) == 0 {
			return data(byte(sub), v)
		}
		if len(arg) != 1 {
			return nak
		}
		f.Funcs[byte(sub)] = arg[0]
		return ack

	case civ.C_SEND_CW:
		if len(body) == 0 {
			return nak
		}
		f.CW = append(f.CW, string(body))
		return ack

	case civ.C_RD_TRXID:
		if sub != 0x00 || len(arg) != 0 {
			return nak
		}
		return data(0x00, f.Addr)

	case civ.C_CTL_MEM:
		switch {
		case sub == civ.S_MEM_VOXGAIN || sub == civ.S_MEM_ANTIVOX:
			if len(arg) == 0 {
				bcd, _ := civ.EncodeLevel(f.Params[byte(sub)])
				return data(append([]byte{byte(sub)}, bcd...)...)
			}
			if len(arg) != 2 {
				return nak
			}
			f.Params[byte(sub)] = civ.DecodeLevel(arg)
			return ack
		case sub == civ.S_MEM_VOXDELAY:
			if len(arg) == 0 {
				bcd, _ := civ.ToBCDBE(uint64(f.Params[byte(sub)]), 2)
				return data(byte(sub), bcd[0])
			}
			if len(arg) != 1 {
				return nak
			}
			f.Params[byte(sub)] = int(civ.FromBCDBE(arg))
			return ack
		case sub == civ.S_MEM_RIT || sub == civ.S_MEM_SATMODE910 || sub == civ.S_MEM_BANDSCOPE:
			var cur byte
			switch sub {
			case civ.S_MEM_RIT:
				cur = f.RITSelect
			case civ.S_MEM_SATMODE910:
				cur = boolByte(f.SatMode)
			case civ.S_MEM_BANDSCOPE:
				cur = boolByte(f.BandScope)
			}
			if len(arg) == 0 {
				return data(byte(sub), cur)
			}
			if len(arg) != 1 {
				return nak
			}
			switch sub {
			case civ.S_MEM_RIT:
				if arg[0] > 2 {
					return nak
				}
				f.RITSelect = arg[0]
			case civ.S_MEM_SATMODE910:
				f.SatMode = arg[0] != 0
			case civ.S_MEM_BANDSCOPE:
				f.BandScope = arg[0] != 0
			}
			return ack
		}
		return nak

	case civ.C_SET_TONE:
		var tone *int
		switch sub {
		case civ.S_TONE_RPTR:
			tone = &f.Bands[f.CurBand].RptrTone
		case civ.S_TONE_SQL:
			tone = &f.Bands[f.CurBand].TSQLTone
		default:
			return nak // no DCS on the IC-910
		}
		if len(arg) == 0 {
			bcd, _ := civ.ToBCDBE(uint64(*tone), 6)
			return data(append([]byte{byte(sub)}, bcd...)...)
		}
		if len(arg) != 3 {
			return nak
		}
		*tone = int(civ.FromBCDBE(arg))
		return ack

	case civ.C_CTL_PTT:
		if sub != civ.S_PTT {
			return nak
		}
		if len(arg) == 0 {
			return data(byte(sub), boolByte(f.PTT))
		}
		if len(arg) != 1 || arg[0] > 1 {
			return nak
		}
		f.PTT = arg[0] == 1
		return ack
	}
	return nak // C_CTL_ANT, C_CTL_RIT, C_SET_PWR, …: not supported by the IC-910
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func (f *FakeRig) reply(cmd byte, data []byte) []byte {
	out := []byte{civ.PR, civ.PR, civ.CTRLID, f.Addr, cmd}
	out = append(out, data...)
	return append(out, civ.FI)
}

// Serve speaks CI-V on rw until it fails: every complete frame is echoed (when
// Echo is set) and answered. Front-panel events (TurnDial, SetFrontPanelMode)
// are pushed onto the same stream while serving.
func (f *FakeRig) Serve(rw io.ReadWriter) error {
	f.attach(rw)
	return f.serve(rw)
}

// attach makes rw the stream front-panel events are pushed to.
func (f *FakeRig) attach(rw io.ReadWriter) {
	f.outMu.Lock()
	f.out = rw
	f.outMu.Unlock()
}

func (f *FakeRig) serve(rw io.ReadWriter) error {
	defer func() {
		f.outMu.Lock()
		f.out = nil
		f.outMu.Unlock()
	}()

	buf := make([]byte, 256)
	var cur []byte
	for {
		n, err := rw.Read(buf)
		for _, c := range buf[:n] {
			if len(cur) == 0 && c != civ.PR {
				continue
			}
			if c == civ.PR && len(cur) > 2 {
				cur = cur[:0]
			}
			cur = append(cur, c)
			if c == civ.FI {
				frame := append([]byte(nil), cur...)
				cur = cur[:0]
				f.respond(frame)
			}
		}
		if err != nil {
			return err
		}
	}
}

func (f *FakeRig) respond(frame []byte) {
	reply := f.Handle(frame)
	var out []byte
	f.mu.Lock()
	echo := f.Echo
	f.mu.Unlock()
	if echo {
		out = append(out, frame...)
	}
	out = append(out, reply...)
	f.write(out)
}

func (f *FakeRig) write(b []byte) {
	if len(b) == 0 {
		return
	}
	f.outMu.Lock()
	defer f.outMu.Unlock()
	if f.out != nil {
		_, _ = f.out.Write(b)
	}
}

// TurnDial simulates the operator tuning the selected VFO from the front
// panel: the state changes and a transceive broadcast (FE FE 00 60 00 <freq>
// FD) is pushed, exactly like the real radio with CI-V transceive on.
func (f *FakeRig) TurnDial(hz uint64) {
	f.mu.Lock()
	f.cur().Freq = hz
	bcd, _ := civ.EncodeFreq(hz)
	frame := append([]byte{civ.PR, civ.PR, civ.BCASTID, f.Addr, civ.C_SND_FREQ}, bcd...)
	f.mu.Unlock()
	f.write(append(frame, civ.FI))
}

// SetFrontPanelMode simulates a mode change on the radio's front panel and
// pushes the transceive broadcast (FE FE 00 60 01 <mode> <filter> FD).
func (f *FakeRig) SetFrontPanelMode(mode, filter byte) {
	f.mu.Lock()
	f.cur().Mode, f.cur().Filter = mode, filter
	frame := []byte{civ.PR, civ.PR, civ.BCASTID, f.Addr, civ.C_SND_MODE, mode, filter, civ.FI}
	f.mu.Unlock()
	f.write(frame)
}

// NewFakeLink connects a Link to f through an in-memory pipe, so the complete
// transport path (guards, echo discard, reply matching, async routing) runs
// against the emulator. Closing the Link stops the emulator.
func NewFakeLink(f *FakeRig, cfg LinkConfig) *Link {
	ctrl, radio := net.Pipe()
	f.attach(radio) // before returning, so an immediate TurnDial is not lost
	go func() {
		_ = f.serve(radio)
		radio.Close()
	}()
	return NewLink(ctrl, cfg)
}
