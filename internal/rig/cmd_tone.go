package rig

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// SetCTCSS sets the CTCSS tone frequency in Hz (applied to both repeater and
// squelch tone). Hamlib sends it as tenths of Hz in 3 big-endian BCD bytes.
func (r *Rig) SetCTCSS(tone float64) error {
	tenth := int(tone/0.1 + 0.5)
	data, err := civ.ToBCDBE(uint64(tenth), 6)
	if err != nil {
		return err
	}
	for _, sub := range []byte{civ.S_TONE_RPTR, civ.S_TONE_SQL} {
		ack, _, err := r.send(civ.C_SET_TONE, int(sub), data, false)
		if !ack || err != nil {
			return rigErr("set_ctcss", ack, err)
		}
	}
	r.st.mu.Lock()
	r.st.ctcss = tone
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("ctcss", 0))
	return nil
}

// GetCTCSS reads the CTCSS tone frequency in Hz (3 big-endian BCD bytes of
// tenths of Hz).
func (r *Rig) GetCTCSS() (float64, error) {
	ack, resp, err := r.send(civ.C_SET_TONE, int(civ.S_TONE_RPTR), nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_ctcss", ack, err)
	}
	if len(resp) < 3 {
		return 0, errors.New("rig: get_ctcss: short readback")
	}
	hz := float64(civ.FromBCDBE(resp[:3])) * 0.1
	r.st.mu.Lock()
	r.st.ctcss = hz
	r.st.mu.Unlock()
	return hz, nil
}

// SetCTCSSSQL enables/disables CTCSS squelch (RIG_FUNC_TSQL).
func (r *Rig) SetCTCSSSQL(on bool) error {
	b := byte(0)
	if on {
		b = 1
	}
	ack, _, err := r.send(civ.C_CTL_FUNC, int(civ.S_FUNC_TSQL), []byte{b}, false)
	if !ack || err != nil {
		return rigErr("set_ctcss_sql", ack, err)
	}
	r.st.mu.Lock()
	r.st.ctcssSQL = on
	r.st.mu.Unlock()
	return nil
}

// SetDCS sets a DTCS code (0 clears). D6: implemented where the unit supports it.
func (r *Rig) SetDCS(code int) error {
	if code < 0 || code > 798 {
		return fmt.Errorf("rig: invalid DCS code %d", code)
	}
	data, err := encodeLevel(code)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_SET_TONE, int(civ.S_TONE_DTCS), data, false)
	if !ack || err != nil {
		return rigErr("set_dcs", ack, err)
	}
	r.st.mu.Lock()
	r.st.dcs = code
	r.st.mu.Unlock()
	return nil
}

// GetDCS reads the DTCS code (0 = none).
// GetDCS reads the DTCS code (0 = none). Falls back to the last-set cached value
// when a unit does not return a readback, so the control surface stays usable.
func (r *Rig) GetDCS() (int, error) {
	if ack, resp, err := r.send(civ.C_SET_TONE, int(civ.S_TONE_DTCS), nil, true); ack && err == nil && len(resp) > 0 {
		v := int(resp[0])
		r.st.mu.Lock()
		r.st.dcs = v
		r.st.mu.Unlock()
		return v, nil
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.dcs, nil // fall back to cached value
}

// SetRptrShift sets the repeater shift direction via the split/duplex control.
func (r *Rig) SetRptrShift(s Shift) error {
	var sub byte
	switch s {
	case ShiftMinus:
		sub = civ.S_SPL_DUP_NEG
	case ShiftPlus:
		sub = civ.S_SPL_DUP_POS
	default:
		sub = civ.S_SPL_SIMPLEX
	}
	ack, _, err := r.send(civ.C_CTL_SPL, int(sub), nil, false)
	if !ack || err != nil {
		return rigErr("set_rptr_shift", ack, err)
	}
	r.st.mu.Lock()
	r.st.rptrShift = s
	r.st.mu.Unlock()
	return nil
}

// SetRptrOffs sets the repeater/duplex offset in Hz.
func (r *Rig) SetRptrOffs(hz int) error {
	data, err := encodeSignedHz(hz)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_CTL_DUP_OFFS, civ.SNone, data, false)
	if !ack || err != nil {
		return rigErr("set_rptr_offs", ack, err)
	}
	r.st.mu.Lock()
	r.st.rptrOffs = hz
	r.st.mu.Unlock()
	return nil
}

// GetRptrOffs reads the repeater/duplex offset in Hz.
func (r *Rig) GetRptrOffs() (int, error) {
	ack, resp, err := r.send(civ.C_R_O_DUP_OFFS, civ.SNone, nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_rptr_offs", ack, err)
	}
	if len(resp) < 5 {
		return 0, errors.New("rig: get_rptr_offs: short readback")
	}
	v := int(civ.FromBCD(resp[:5]))
	r.st.mu.Lock()
	r.st.rptrOffs = v
	r.st.mu.Unlock()
	return v, nil
}
