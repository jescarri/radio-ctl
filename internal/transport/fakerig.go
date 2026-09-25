package transport

import (
	"sync"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// FakeRig implements Transport by emulating an IC-910. It parses incoming
// CI-V frames (FE FE addr ctrl cmd [sub] data FD), updates its internal
// state, and answers with ACK (0xFB) plus the correct read-back payload for
// get/read commands — the same command bytes a real rig would see. It is the
// CI-free test double: no serial port is ever opened.
type FakeRig struct {
	// Addr is the expected CI-V address; frames addressed elsewhere are NAK'd.
	Addr byte

	events *EventListener

	mu sync.Mutex // guards all state below

	// Operating state (per VFO).
	Freq     uint64   // Hz, per active VFO (A or MAIN / B or SUB).
	Mode     civ.Mode // LSB/USB/CW/RTTY/FM.
	Passband int      // -1 normal (omit), civ.PD_NARROW_2 narrow.

	VFO byte // Active VFO: S_VFO_A, S_VFO_B, S_VFO_MAIN or S_VFO_SUB.

	PTT bool // Keyed (C_CTL_PTT).
	DCD bool // Data carrier detected (test-injectable).

	// NakCommands, when non-nil, lists CI-V commands FakeRig should NAK — a test
	// hook for exercising rejection/rollback paths.
	NakCommands map[byte]bool

	Split byte // Last C_CTL_SPL sub (S_SPL_*).

	// Levels: C_CTL_LVL sub -> value.
	Levels map[byte]int

	// Funcs: C_CTL_FUNC sub -> on/off.
	Funcs map[byte]bool

	// Meters: C_RD_SQSM sub -> reading (test-settable).
	Meters map[byte]int

	// Additional IC-910 state.
	Ant      byte // S_ANT_1 / S_ANT_2.
	Att      byte // S_ATT_* attenuator setting.
	Power    byte // S_PWR_OFF/ON/STANDBY.
	MemCh    int  // Selected memory channel (C_SET_MEM).
	RIT      int  // Hz (C_CTL_RIT, sub RIT/XIT).
	XIT      int  // Hz.
	Step     int  // Tuning step (C_SET_TS), Hz.
	Tone     int  // CTCSS in 0.1 Hz units (C_SET_TONE rptr/sql); DCS code when DTCS.
	ToneDTCS bool
}

// NewFakeRig returns a FakeRig with IC-910 defaults: 145.000 MHz, USB,
// MAIN VFO, power on, antenna 1, default address 0x60.
func NewFakeRig() *FakeRig {
	return &FakeRig{
		Addr:     DefaultAddr,
		events:   NewEventListener(),
		Freq:     145_000_000,
		Mode:     civ.ModeUSB,
		Passband: civ.PassbandOmit,
		VFO:      civ.S_VFO_MAIN,
		Power:    civ.S_PWR_ON,
		Ant:      civ.S_ANT_1,
		Att:      civ.S_ATT_OFF,
		Levels:   make(map[byte]int),
		Funcs:    make(map[byte]bool),
		Meters:   make(map[byte]int),
	}
}

// Events returns the transceive-event listener so callers can register a
// callback for unsolicited frames pushed by (or simulated on) the rig.
func (r *FakeRig) Events() *EventListener { return r.events }

// PushTransceive simulates an unsolicited frame pushed by the radio and
// delivers it to registered event callbacks in order.
func (r *FakeRig) PushTransceive(frame []byte) error { return r.events.Push(frame) }

// Close stops the event listener. Safe to call multiple times.
func (r *FakeRig) Close() error { return r.events.Close() }

// SetMeter is a test helper: set a meter reading (C_RD_SQSM sub -> value).
func (r *FakeRig) SetMeter(sub byte, v int) {
	r.mu.Lock()
	r.Meters[sub] = v
	r.mu.Unlock()
}

// SetDCD is a test helper: inject data-carrier state.
func (r *FakeRig) SetDCD(on bool) {
	r.mu.Lock()
	r.DCD = on
	r.mu.Unlock()
}

// Transceive parses the frame, applies it to state, and returns ACK plus any
// read-back payload for get/read commands.
func (r *FakeRig) Transceive(frame []byte, wantData bool) (bool, []byte, error) {
	cmd, sub, data, ok := parseFrame(r.Addr, frame)
	if !ok {
		return false, nil, nil // NAK: malformed or wrong address.
	}
	if r.NakCommands != nil && r.NakCommands[cmd] {
		return false, nil, nil // NAK: test hook
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	switch cmd {
	case civ.C_SET_FREQ:
		if len(data) != 5 {
			return false, nil, nil
		}
		r.Freq = civ.FromBCD(data)
		return true, nil, nil

	case civ.C_RD_FREQ:
		bcd, err := civ.EncodeFreq(r.Freq)
		if err != nil {
			return false, nil, nil
		}
		return true, bcd, nil

	case civ.C_SET_MODE:
		if sub == nil {
			return false, nil, nil
		}
		r.Mode = civ.DecodeMode(*sub, false)
		if len(data) == 1 {
			r.Passband = int(data[0])
		} else {
			r.Passband = civ.PassbandOmit
		}
		return true, nil, nil

	case civ.C_RD_MODE:
		resp := []byte{byte(r.Mode)}
		if r.Passband == civ.PD_NARROW_2 {
			resp = append(resp, byte(civ.PD_NARROW_2))
		}
		return true, resp, nil

	case civ.C_SET_VFO:
		if sub == nil {
			return false, nil, nil
		}
		switch *sub {
		case civ.S_VFO_A, civ.S_VFO_B, civ.S_VFO_MAIN, civ.S_VFO_SUB:
			r.VFO = *sub
			return true, nil, nil
		case civ.S_VFO_XCHG:
			if r.VFO == civ.S_VFO_MAIN {
				r.VFO = civ.S_VFO_SUB
			} else if r.VFO == civ.S_VFO_SUB {
				r.VFO = civ.S_VFO_MAIN
			} else if r.VFO == civ.S_VFO_A {
				r.VFO = civ.S_VFO_B
			} else {
				r.VFO = civ.S_VFO_A
			}
			return true, nil, nil
		default:
			return false, nil, nil
		}

	case civ.C_SET_MEM:
		if len(data) != 1 {
			return false, nil, nil
		}
		r.MemCh = int(data[0])
		return true, nil, nil

	case civ.C_CTL_SCAN:
		if sub == nil {
			return false, nil, nil
		}
		return true, nil, nil // Scan state is fire-and-forget in the emulator.

	case civ.C_CTL_SPL:
		if sub == nil {
			return false, nil, nil
		}
		r.Split = *sub
		return true, nil, nil

	case civ.C_SET_TS:
		if len(data) != 1 {
			return false, nil, nil
		}
		r.Step = int(data[0])
		return true, nil, nil

	case civ.C_CTL_ATT:
		if sub == nil {
			return false, nil, nil
		}
		switch *sub {
		case civ.S_ATT_OFF, civ.S_ATT_6DB, civ.S_ATT_10DB, civ.S_ATT_20DB:
			r.Att = *sub
			return true, nil, nil
		default:
			return false, nil, nil
		}

	case civ.C_CTL_ANT:
		if sub == nil {
			return false, nil, nil
		}
		switch *sub {
		case civ.S_ANT_1, civ.S_ANT_2:
			r.Ant = *sub
			return true, nil, nil
		default:
			return false, nil, nil
		}

	case civ.C_CTL_LVL:
		if sub == nil || len(data) != 1 || !knownLevel(*sub) {
			return false, nil, nil
		}
		r.Levels[*sub] = int(data[0])
		return true, nil, nil

	case civ.C_RD_SQSM:
		if sub == nil || !knownMeter(*sub) {
			return false, nil, nil
		}
		v := r.Meters[*sub] // unset meters read back as 0.
		return true, []byte{byte(v)}, nil

	case civ.C_CTL_FUNC:
		if sub == nil || len(data) != 1 || !knownFunc(*sub) {
			return false, nil, nil
		}
		r.Funcs[*sub] = data[0] != 0
		return true, nil, nil

	case civ.C_SEND_CW:
		return true, nil, nil // Morse transmission is fire-and-forget.

	case civ.C_SET_PWR:
		if sub == nil {
			return false, nil, nil
		}
		switch *sub {
		case civ.S_PWR_OFF, civ.S_PWR_ON, civ.S_PWR_STANDBY:
			r.Power = *sub
			return true, nil, nil
		default:
			return false, nil, nil
		}

	case civ.C_RD_TRXID:
		return true, []byte("IC-910"), nil

	case civ.C_CTL_MEM: // IC-910H parameters; store like levels.
		if sub == nil || len(data) != 1 {
			return false, nil, nil
		}
		r.Levels[*sub] = int(data[0])
		return true, nil, nil

	case civ.C_SET_TONE:
		if sub == nil {
			return false, nil, nil
		}
		switch *sub {
		case civ.S_TONE_RPTR, civ.S_TONE_SQL:
			r.ToneDTCS = false
			// CTCSS is sent as tenths of Hz in 3 big-endian BCD bytes (Hamlib).
			if len(data) >= 3 {
				r.Tone = int(civ.FromBCDBE(data[:3]))
			} else if len(data) >= 1 {
				r.Tone = int(data[0])
			}
			return true, nil, nil
		case civ.S_TONE_DTCS:
			r.ToneDTCS = true
			if len(data) >= 1 {
				r.Tone = int(data[0])
			}
			return true, nil, nil
		default:
			return false, nil, nil
		}

	case civ.C_CTL_PTT:
		if sub == nil || len(data) != 1 {
			return false, nil, nil
		}
		r.PTT = data[0] != 0
		return true, nil, nil

	case civ.C_CTL_RIT:
		if sub == nil || len(data) != 5 {
			return false, nil, nil
		}
		v := int(civ.FromBCD(data))
		switch *sub {
		case civ.S_RIT_RIT:
			r.RIT = v
		case civ.S_RIT_XIT:
			r.XIT = v
		default:
			return false, nil, nil
		}
		return true, nil, nil

	// Fire-and-forget memory operations: acknowledged, no state change needed.
	case civ.C_WR_MEM, civ.C_MEM2VFO, civ.C_CLR_MEM:
		return true, nil, nil

	default:
		return false, nil, nil // NAK: unknown command.
	}
}

// knownLevel reports whether sub is a valid C_CTL_LVL level (S_LV_*).
func knownLevel(sub byte) bool {
	switch sub {
	case civ.S_LV_AF, civ.S_LV_RF, civ.S_LV_SQL, civ.S_LV_IF, civ.S_LV_APF,
		civ.S_LV_NR, civ.S_LV_CWPITCH, civ.S_LV_RFPWR, civ.S_LV_MICGAIN,
		civ.S_LV_KEYSPD, civ.S_LV_NOTCHF, civ.S_LV_COMP, civ.S_LV_VOXGAIN,
		civ.S_LV_ANTIVOX, civ.S_LV_CONTRAST, civ.S_LV_BRIGHT:
		return true
	}
	return false
}

// knownFunc reports whether sub is a valid C_CTL_FUNC function (S_FUNC_*).
func knownFunc(sub byte) bool {
	switch sub {
	case civ.S_FUNC_PAMP, civ.S_FUNC_AGC, civ.S_FUNC_NB, civ.S_FUNC_APF,
		civ.S_FUNC_NR, civ.S_FUNC_ANF, civ.S_FUNC_TONE, civ.S_FUNC_TSQL,
		civ.S_FUNC_COMP, civ.S_FUNC_VOX, civ.S_FUNC_BKIN, civ.S_FUNC_AFC,
		civ.S_FUNC_DIAL_LK, civ.S_FUNC_SATM:
		return true
	}
	return false
}

// knownMeter reports whether sub is a valid C_RD_SQSM meter (S_METER_*).
func knownMeter(sub byte) bool {
	switch sub {
	case civ.S_METER_SQL, civ.S_METER_SML, civ.S_METER_RFML,
		civ.S_METER_SWR, civ.S_METER_ALC, civ.S_METER_COMP:
		return true
	}
	return false
}

// parseFrame validates the preamble, address, control byte and terminator,
// then splits out cmd / sub / data for known sub-command-bearing commands.
func parseFrame(addr byte, frame []byte) (cmd byte, sub *byte, data []byte, ok bool) {
	if len(frame) < 6 || frame[0] != civ.PR || frame[1] != civ.PR || frame[len(frame)-1] != civ.FI {
		return 0, nil, nil, false
	}
	if frame[2] != addr || frame[3] != civ.CTRLID {
		return 0, nil, nil, false
	}
	cmd = frame[4]
	body := frame[5 : len(frame)-1]

	switch cmd {
	case civ.C_SET_MODE, civ.C_SET_VFO, civ.C_CTL_SCAN, civ.C_CTL_SPL,
		civ.C_CTL_ATT, civ.C_CTL_ANT, civ.C_CTL_LVL, civ.C_RD_SQSM,
		civ.C_CTL_FUNC, civ.C_SET_PWR, civ.C_CTL_MEM, civ.C_SET_TONE,
		civ.C_CTL_PTT, civ.C_CTL_RIT:
		if len(body) < 1 {
			return 0, nil, nil, false
		}
		s := body[0]
		sub = &s
		data = body[1:]
	default:
		data = body
	}
	return cmd, sub, data, true
}
