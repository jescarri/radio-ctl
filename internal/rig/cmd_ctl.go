package rig

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// SetRIT sets the RIT offset in Hz.
func (r *Rig) SetRIT(hz int) error { return r.setRitXit(true, hz) }

// GetRIT reads the RIT offset in Hz. Some ICOM units return a short or no
// readback for C_CTL_RIT; in that case we fall back to the last value we set
// (tracked in state) rather than erroring, so the control surface stays usable.
func (r *Rig) GetRIT() (int, error) {
	if ack, resp, err := r.send(civ.C_CTL_RIT, int(civ.S_RIT_FREQ), nil, true); ack && err == nil && len(resp) >= 5 {
		v := int(civ.FromBCD(resp[:5]))
		r.st.mu.Lock()
		r.st.rit = v
		r.st.mu.Unlock()
		return v, nil
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.rit, nil // fall back to cached value
}

// SetXIT sets the XIT offset in Hz.
func (r *Rig) SetXIT(hz int) error { return r.setRitXit(false, hz) }

// GetXIT reads the XIT offset in Hz (falls back to cache on short readback).
func (r *Rig) GetXIT() (int, error) {
	if ack, resp, err := r.send(civ.C_CTL_RIT, int(civ.S_RIT_FREQ), nil, true); ack && err == nil && len(resp) >= 5 {
		v := int(civ.FromBCD(resp[:5]))
		r.st.mu.Lock()
		r.st.xit = v
		r.st.mu.Unlock()
		return v, nil
	}
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.xit, nil // fall back to cached value
}

// ritLimit returns the max |Hz| RIT/XIT offset for a mode (D1): ±5 kHz on FM,
// ±1 kHz on SSB/CW/AM.
func ritLimit(m civ.Mode) int {
	if m == civ.ModeFM {
		return 5000
	}
	return 1000
}

func (r *Rig) setRitXit(isRIT bool, hz int) error {
	// Range enforcement (D1): the allowed offset depends on the current mode.
	r.st.mu.RLock()
	mode := r.st.mode[r.st.activeVFO]
	r.st.mu.RUnlock()
	limit := ritLimit(mode)
	if abs(hz) > limit {
		what := "RIT"
		if !isRIT {
			what = "XIT"
		}
		return fmt.Errorf("rig: %s offset %d Hz out of range for %s (max ±%d Hz)", what, hz, mode.String(), limit)
	}

	sub := byte(civ.S_RIT_RIT)
	if !isRIT {
		sub = civ.S_RIT_XIT
	}
	data, err := encodeSignedHz(hz)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_CTL_RIT, int(sub), data, false)
	if !ack || err != nil {
		return rigErr("set_rit/xit", ack, err)
	}
	r.st.mu.Lock()
	if isRIT {
		r.st.rit = hz
	} else {
		r.st.xit = hz
	}
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("rit", 0))
	return nil
}

// SetAnt selects antenna 1 or 2.
func (r *Rig) SetAnt(n int) error {
	var sub byte
	switch n {
	case 1:
		sub = civ.S_ANT_1
	case 2:
		sub = civ.S_ANT_2
	default:
		return fmt.Errorf("rig: invalid antenna %d", n)
	}
	ack, _, err := r.send(civ.C_CTL_ANT, int(sub), nil, false)
	if !ack || err != nil {
		return rigErr("set_ant", ack, err)
	}
	r.st.mu.Lock()
	r.st.ant = n
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("ant", 0))
	return nil
}

// GetAnt reads the current antenna (1 or 2).
func (r *Rig) GetAnt() (int, error) {
	ack, resp, err := r.send(civ.C_CTL_ANT, civ.SNone, nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_ant", ack, err)
	}
	n := 1
	if len(resp) > 0 && resp[0] == civ.S_ANT_2 {
		n = 2
	}
	r.st.mu.Lock()
	r.st.ant = n
	r.st.mu.Unlock()
	return n, nil
}

// SetAtt sets the attenuator in dB (0 = off).
func (r *Rig) SetAtt(dB int) error {
	var sub byte
	switch dB {
	case 0:
		sub = civ.S_ATT_OFF
	case 6:
		sub = civ.S_ATT_6DB
	case 10:
		sub = civ.S_ATT_10DB
	case 20:
		sub = civ.S_ATT_20DB
	default:
		return fmt.Errorf("rig: unsupported attenuator %d dB", dB)
	}
	ack, _, err := r.send(civ.C_CTL_ATT, int(sub), nil, false)
	if !ack || err != nil {
		return rigErr("set_att", ack, err)
	}
	r.st.mu.Lock()
	r.st.att = dB
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("att", 0))
	return nil
}

// GetAtt reads the current attenuator setting in dB.
func (r *Rig) GetAtt() (int, error) {
	ack, resp, err := r.send(civ.C_CTL_ATT, civ.SNone, nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_att", ack, err)
	}
	if len(resp) == 0 {
		return 0, errors.New("rig: get_att: empty readback")
	}
	switch resp[0] {
	case civ.S_ATT_6DB:
		return 6, nil
	case civ.S_ATT_10DB:
		return 10, nil
	case civ.S_ATT_20DB:
		return 20, nil
	default:
		return 0, nil
	}
}

// SetFunc sets a function on/off.
func (r *Rig) SetFunc(f Func, on bool) error {
	if !f.valid() {
		return fmt.Errorf("rig: invalid func %d", int(f))
	}
	b := byte(0)
	if on {
		b = 1
	}
	ack, _, err := r.send(civ.C_CTL_FUNC, int(f), []byte{b}, false)
	if !ack || err != nil {
		return rigErr("set_func", ack, err)
	}
	r.st.mu.Lock()
	r.st.funcs[f] = on
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("func:"+f.name(), 0))
	return nil
}

// GetFunc reads a function's on/off state.
func (r *Rig) GetFunc(f Func) (bool, error) {
	if !f.valid() {
		return false, fmt.Errorf("rig: invalid func %d", int(f))
	}
	ack, resp, err := r.send(civ.C_CTL_FUNC, int(f), nil, true)
	if !ack || err != nil {
		return false, rigErr("get_func", ack, err)
	}
	on := len(resp) > 0 && resp[0] == 1
	r.st.mu.Lock()
	r.st.funcs[f] = on
	r.st.mu.Unlock()
	return on, nil
}

// SetLevel sets a level value (0-255).
func (r *Rig) SetLevel(l Level, v int) error {
	if !l.valid() {
		return fmt.Errorf("rig: invalid level %d", int(l))
	}
	data, err := encodeLevel(v)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_CTL_LVL, int(l), data, false)
	if !ack || err != nil {
		return rigErr("set_level", ack, err)
	}
	r.st.mu.Lock()
	r.st.levels[l] = v
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("level:"+l.name(), 0))
	return nil
}

// GetLevel reads a level value.
func (r *Rig) GetLevel(l Level) (int, error) {
	if !l.valid() {
		return 0, fmt.Errorf("rig: invalid level %d", int(l))
	}
	ack, resp, err := r.send(civ.C_CTL_LVL, int(l), nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_level", ack, err)
	}
	if len(resp) == 0 {
		return 0, errors.New("rig: get_level: empty readback")
	}
	v := int(resp[0])
	r.st.mu.Lock()
	r.st.levels[l] = v
	r.st.mu.Unlock()
	return v, nil
}

// GetMeter reads a meter (S/SWR/ALC/COMP) and publishes it on the bus.
func (r *Rig) GetMeter(m Meter) (int, error) {
	if !m.valid() {
		return 0, fmt.Errorf("rig: invalid meter %d", int(m))
	}
	ack, resp, err := r.send(civ.C_RD_SQSM, int(m), nil, true)
	if !ack || err != nil {
		return 0, rigErr("get_meter", ack, err)
	}
	v := 0
	if len(resp) > 0 {
		v = int(resp[0])
	}
	r.bus.Publish(MeterEvent(m.name(), v))
	return v, nil
}
