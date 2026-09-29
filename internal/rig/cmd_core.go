package rig

import (
	"errors"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// GetFreq reads the operating frequency for vfo. On a transient wire failure or
// short readback it falls back to the authoritative cache (T17/D8) so a flaky
// 19200-baud link doesn't break the control surface; it only errors when there's
// neither a live readback nor a cached value.
func (r *Rig) GetFreq(vfo VFO) (uint64, error) {
	if ack, resp, err := r.send(civ.C_RD_FREQ, civ.SNone, nil, true); ack && err == nil && len(resp) >= 5 {
		f := civ.FromBCD(resp[:5])
		r.setFreqCache(vfo, f)
		return f, nil
	}
	if cached := r.freqOf(vfo); cached > 0 {
		return cached, nil // fall back to authoritative cache
	}
	return 0, errors.New("rig: get_freq: no live readback and no cached frequency")
}

// SetFreq sets the operating frequency for vfo.
// SetFreq sets the frequency for vfo. It applies the write to the cache
// optimistically (D8) so UI/WS subscribers reflect it immediately, then rolls
// back if the rig rejects the frame.
func (r *Rig) SetFreq(vfo VFO, hz uint64) error {
	data, err := civ.EncodeFreq(hz)
	if err != nil {
		return err
	}
	prev := r.freqOf(vfo)
	r.setFreqCache(vfo, hz) // optimistic
	ack, _, err := r.send(civ.C_SET_FREQ, civ.SNone, data, false)
	if !ack || err != nil {
		r.setFreqCache(vfo, prev) // rollback on NAK/error
		return rigErr("set_freq", ack, err)
	}
	r.bus.Publish(StateChanged("freq", vfo))
	return nil
}

// GetMode reads the operating mode and passband for vfo. Like GetFreq it falls
// back to the authoritative cache on a transient wire failure or empty readback,
// erroring only when there's neither a live readback nor a cached value.
func (r *Rig) GetMode(vfo VFO) (civ.Mode, int, error) {
	if ack, resp, err := r.send(civ.C_RD_MODE, civ.SNone, nil, true); ack && err == nil && len(resp) > 0 {
		m := civ.DecodeMode(resp[0], r.modeQuirk())
		pb := -1
		if len(resp) > 1 {
			pb = int(resp[1])
		}
		r.setModeCache(vfo, m, pb)
		return m, pb, nil
	}
	if m, pb, ok := r.modeCached(vfo); ok {
		return m, pb, nil // fall back to authoritative cache
	}
	return 0, -1, errors.New("rig: get_mode: no live readback and no cached mode")
}

// modeQuirk returns the D5 firmware-flag state under lock.
func (r *Rig) modeQuirk() bool {
	r.capsMu.RLock()
	defer r.capsMu.RUnlock()
	return r.caps.ModeMapQuirk
}

// SetMode sets the operating mode (and passband when pb != civ.PassbandOmit),
// applied optimistically with rollback on rejection (D8).
func (r *Rig) SetMode(vfo VFO, m civ.Mode, pb int) error {
	mb := civ.EncodeMode(m, r.modeQuirk())
	var data []byte
	if pb != civ.PassbandOmit && pb >= 0 {
		data = []byte{byte(pb)}
	}
	prevM, prevPB := r.modeOf(vfo)
	r.setModeCache(vfo, m, pb) // optimistic
	ack, _, err := r.send(civ.C_SET_MODE, int(mb), data, false)
	if !ack || err != nil {
		r.setModeCache(vfo, prevM, prevPB) // rollback on NAK/error
		return rigErr("set_mode", ack, err)
	}
	r.bus.Publish(StateChanged("mode", vfo))
	return nil
}

// GetVFO returns the currently active VFO (authoritatively tracked; the IC-910
// has no direct read-VFO CI-V command).
func (r *Rig) GetVFO() (VFO, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.activeVFO, nil
}

// SetVFO selects the active VFO. VFOMem is entered via C_SET_MEM and is not a
// valid argument here.
func (r *Rig) SetVFO(v VFO) error {
	sub, ok := v.vfoSub()
	if !ok {
		return ErrNotImplemented
	}
	ack, _, err := r.send(civ.C_SET_VFO, int(sub), nil, false)
	if !ack || err != nil {
		return rigErr("set_vfo", ack, err)
	}
	r.st.mu.Lock()
	r.st.activeVFO = v
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("vfo", v))
	return nil
}

// XCHG exchanges the MAIN and SUB VFOs.
func (r *Rig) XCHG() error {
	ack, _, err := r.send(civ.C_SET_VFO, int(civ.S_VFO_XCHG), nil, false)
	if !ack || err != nil {
		return rigErr("xchg", ack, err)
	}
	r.st.mu.Lock()
	switch r.st.activeVFO {
	case VFOMain:
		r.st.activeVFO = VFOSub
	case VFOSub:
		r.st.activeVFO = VFOMain
	}
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("vfo", 0))
	return nil
}

// SetPTT keys or unkeys the transmitter, gated by the active PTTPolicy. A
// blocked decision returns ErrPTTBlocked without touching the wire or cache.
func (r *Rig) SetPTT(on bool) error {
	d := r.pttPol.Decide(on)
	if !d.Allow {
		return &ErrPTTBlocked{Reason: d.Reason}
	}
	b := byte(0)
	if on {
		b = 1
	}
	ack, _, err := r.send(civ.C_CTL_PTT, int(civ.S_PTT), []byte{b}, false)
	if !ack || err != nil {
		return rigErr("set_ptt", ack, err)
	}
	r.st.mu.Lock()
	r.st.ptt = on
	r.st.mu.Unlock()
	r.bus.Publish(PTTEvent(on))
	return nil
}

// GetPTT returns the last known PTT state (authoritatively tracked).
func (r *Rig) GetPTT() (bool, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.ptt, nil
}

// GetDCD reads the squelch condition as a data-carrier-detect flag.
func (r *Rig) GetDCD() (bool, error) {
	ack, resp, err := r.send(civ.C_RD_SQSM, int(civ.S_METER_SQL), nil, true)
	if !ack || err != nil {
		return false, rigErr("get_dcd", ack, err)
	}
	dcd := len(resp) > 0 && resp[0] == 1
	r.st.mu.Lock()
	r.st.dcd = dcd
	r.st.mu.Unlock()
	r.bus.Publish(DCDEvent(dcd))
	return dcd, nil
}

// SetSplit sets the split/duplex mode.
func (r *Rig) SetSplit(m SplitMode) error {
	if !m.valid() {
		return errors.New("rig: invalid split mode")
	}
	ack, _, err := r.send(civ.C_CTL_SPL, int(m), nil, false)
	if !ack || err != nil {
		return rigErr("set_split", ack, err)
	}
	r.st.mu.Lock()
	r.st.split = m
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("split", 0))
	return nil
}

// GetSplit returns the last split/duplex mode set.
func (r *Rig) GetSplit() (SplitMode, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.split, nil
}
