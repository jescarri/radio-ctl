package rig

import (
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Tones are in tenths of Hz throughout (Hamlib tone_t): 88.5 Hz = 885.

// GetCTCSSTone reads the repeater (encode) tone (icom_get_ctcss_tone, 1B 00).
// A tone outside the standard list is EPROTO, as upstream.
func (s *Session) GetCTCSSTone(v VFO) (int, error) {
	return s.getTone(v, "get_ctcss_tone", civ.S_TONE_RPTR, "ctcss")
}

// SetCTCSSTone writes the repeater tone (icom_set_ctcss_tone). Only the 50
// standard tones are accepted (EINVAL otherwise). It does not switch the tone
// encoder on; use SetFunc(TONE).
func (s *Session) SetCTCSSTone(v VFO, tenths int) error {
	return s.setTone(v, "set_ctcss_tone", civ.S_TONE_RPTR, "ctcss", tenths)
}

// GetCTCSSSql reads the tone-squelch tone (icom_get_ctcss_sql, 1B 01).
func (s *Session) GetCTCSSSql(v VFO) (int, error) {
	return s.getTone(v, "get_ctcss_sql", civ.S_TONE_SQL, "ctcss_sql")
}

// SetCTCSSSql writes the tone-squelch tone (icom_set_ctcss_sql). It does not
// switch tone squelch on; use SetFunc(TSQL).
func (s *Session) SetCTCSSSql(v VFO, tenths int) error {
	return s.setTone(v, "set_ctcss_sql", civ.S_TONE_SQL, "ctcss_sql", tenths)
}

func (s *Session) getTone(v VFO, op string, sub int, key string) (int, error) {
	var tone int
	err := s.onVFO(v, func(eff VFO) error {
		p, err := s.query(op, civ.C_SET_TONE, sub, 3)
		if err != nil {
			return err
		}
		tone = int(civ.FromBCDBE(p[:3]))
		if !validTone(tone) {
			return errf(EPROTO, op, "radio reported non-standard tone %d", tone)
		}
		s.r.st.update(func(st *state) { st.tones[key] = tone })
		s.r.st.displayUpdate(eff, func(d *Display) { setToneField(d, key, tone) })
		return nil
	})
	return tone, err
}

func (s *Session) setTone(v VFO, op string, sub int, key string, tenths int) error {
	if !validTone(tenths) {
		return errf(EINVAL, op, "%d.%d Hz is not a standard CTCSS tone", tenths/10, tenths%10)
	}
	data, _ := civ.ToBCDBE(uint64(tenths), 6)
	return s.onVFO(v, func(eff VFO) error {
		if err := s.set(op, civ.C_SET_TONE, sub, data); err != nil {
			return err
		}
		s.r.st.update(func(st *state) { st.tones[key] = tenths })
		band := s.r.st.displayUpdate(eff, func(d *Display) { setToneField(d, key, tenths) })
		s.r.bus.Publish(Event{Kind: EventTone, VFO: band, Name: key, Value: ptrF(float64(tenths) / 10), Source: "cat"})
		return nil
	})
}

func setToneField(d *Display, key string, tenths int) {
	if key == "ctcss" {
		d.ToneHz = float64(tenths) / 10
	} else {
		d.TSQLHz = float64(tenths) / 10
	}
}

// --- repeater -----------------------------------------------------------------

// SetRptrShift sets simplex / duplex- / duplex+ (icom_set_rptr_shift,
// C_CTL_SPL 10/11/12).
func (s *Session) SetRptrShift(v VFO, sh Shift) error {
	var sub byte
	switch sh {
	case ShiftNone:
		sub = civ.S_SPL_SIMPLEX
	case ShiftMinus:
		sub = civ.S_SPL_DUP_NEG
	case ShiftPlus:
		sub = civ.S_SPL_DUP_POS
	default:
		return errf(EINVAL, "set_rptr_shift", "invalid shift")
	}
	return s.onVFO(v, func(eff VFO) error {
		if err := s.set("set_rptr_shift", civ.C_CTL_SPL, int(sub), nil); err != nil {
			return err
		}
		s.r.st.update(func(st *state) { st.shift[eff] = sh })
		band := s.r.st.displayUpdate(eff, func(d *Display) { d.Shift = sh.String() })
		s.r.bus.Publish(Event{Kind: EventRepeat, Name: "shift", VFO: band, Text: sh.String(), Source: "cat"})
		return nil
	})
}

// RptrShift returns the shift last set through radio-ctl for v. The IC-910
// cannot report it (Hamlib has no get_rptr_shift for it: ENAVAIL).
func (r *Rig) RptrShift(v VFO) (Shift, bool) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	if v == VFOCurr {
		v = r.st.cur
	}
	sh, ok := r.st.shift[v]
	return sh, ok
}

// SetRptrOffs sets the duplex offset (icom_set_rptr_offs: 3 BCD bytes of
// 100 Hz units, C_CTL_DUP_OFFS 0x0D).
func (s *Session) SetRptrOffs(v VFO, hz int) error {
	if hz < 0 {
		return errf(EINVAL, "set_rptr_offs", "offset must be positive (use the shift for direction)")
	}
	data, err := civ.ToBCD(uint64(hz/100), civ.OffsetBytesIC910*2)
	if err != nil {
		return errf(EINVAL, "set_rptr_offs", "offset %d Hz out of range", hz)
	}
	return s.onVFO(v, func(eff VFO) error {
		if err := s.set("set_rptr_offs", civ.C_CTL_DUP_OFFS, civ.SNone, data); err != nil {
			return err
		}
		s.r.st.update(func(st *state) { st.offset = hz / 100 * 100 })
		band := s.r.st.displayUpdate(eff, func(d *Display) { d.OffsetHz = hz / 100 * 100 })
		s.r.bus.Publish(Event{Kind: EventRepeat, Name: "offset", VFO: band, Value: ptrF(float64(hz)), Source: "cat"})
		return nil
	})
}

// GetRptrOffs reads the duplex offset (icom_get_rptr_offs, C_R_O_DUP_OFFS).
func (s *Session) GetRptrOffs(v VFO) (int, error) {
	var hz int
	err := s.onVFO(v, func(eff VFO) error {
		p, err := s.query("get_rptr_offs", civ.C_R_O_DUP_OFFS, civ.SNone, civ.OffsetBytesIC910)
		if err != nil {
			return err
		}
		if len(p) != civ.OffsetBytesIC910 {
			return errf(ERJCTED, "get_rptr_offs", "unexpected offset length %d", len(p))
		}
		hz = int(civ.FromBCD(p)) * 100
		s.r.st.update(func(st *state) { st.offset = hz })
		s.r.st.displayUpdate(eff, func(d *Display) { d.OffsetHz = hz })
		return nil
	})
	return hz, err
}
