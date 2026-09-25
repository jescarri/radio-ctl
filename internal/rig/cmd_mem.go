package rig

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// SetMem selects a memory channel (1-99 MEM, 100-105 EDGE, 106 CALL).
func (r *Rig) SetMem(n int) error {
	if n < r.caps.MemChannelsMin || n > r.caps.CallChannel {
		return fmt.Errorf("rig: memory channel %d out of range", n)
	}
	data, err := encodeLevel(n)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_SET_MEM, civ.SNone, data, false)
	if !ack || err != nil {
		return rigErr("set_mem", ack, err)
	}
	r.st.mu.Lock()
	r.st.memCh = n
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("mem", 0))
	return nil
}

// GetMem returns the last memory channel selected.
func (r *Rig) GetMem() (int, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.memCh, nil
}

// WriteMem writes the current VFO contents into the selected memory channel.
func (r *Rig) WriteMem() error {
	ack, _, err := r.send(civ.C_WR_MEM, civ.SNone, nil, false)
	if !ack || err != nil {
		return rigErr("write_mem", ack, err)
	}
	return nil
}

// Mem2VFO transfers the selected memory channel contents to the VFO.
func (r *Rig) Mem2VFO() error {
	ack, _, err := r.send(civ.C_MEM2VFO, civ.SNone, nil, false)
	if !ack || err != nil {
		return rigErr("mem2vfo", ack, err)
	}
	return nil
}

// ClearMem clears the selected memory channel (D10). The UI layer is responsible
// for the explicit-confirmation gate; this method performs the CI-V operation.
func (r *Rig) ClearMem() error {
	ack, _, err := r.send(civ.C_CLR_MEM, civ.SNone, nil, false)
	if !ack || err != nil {
		return rigErr("clear_mem", ack, err)
	}
	return nil
}

// Scan starts/stops/controls scanning.
func (r *Rig) Scan(op ScanOp) error {
	if !op.valid() {
		return fmt.Errorf("rig: invalid scan op %d", int(op))
	}
	ack, _, err := r.send(civ.C_CTL_SCAN, int(op), nil, false)
	if !ack || err != nil {
		return rigErr("scan", ack, err)
	}
	return nil
}

// VFOOp performs a VFO operation (select A/B/MAIN/SUB or exchange).
func (r *Rig) VFOOp(op VFOOp) error {
	sub, ok := op.vfoOpSub()
	if !ok {
		return ErrNotImplemented
	}
	ack, _, err := r.send(civ.C_SET_VFO, int(sub), nil, false)
	if !ack || err != nil {
		return rigErr("vfo_op", ack, err)
	}
	switch op {
	case VFOSelectA:
		r.setActiveVFO(VFOA)
	case VFOSelectB:
		r.setActiveVFO(VFOMB)
	case VFOSelectMain:
		r.setActiveVFO(VFOMain)
	case VFOSelectSub:
		r.setActiveVFO(VFOSub)
	}
	return nil
}

func (r *Rig) setActiveVFO(v VFO) {
	r.st.mu.Lock()
	r.st.activeVFO = v
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("vfo", v))
}

// SetPower sets the power state (off/on/standby).
func (r *Rig) SetPower(p PowerState) error {
	if !p.valid() {
		return fmt.Errorf("rig: invalid power state %d", int(p))
	}
	ack, _, err := r.send(civ.C_SET_PWR, int(p), nil, false)
	if !ack || err != nil {
		return rigErr("set_power", ack, err)
	}
	r.st.mu.Lock()
	r.st.power = p
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("power", 0))
	return nil
}

// GetPower returns the last power state set.
func (r *Rig) GetPower() (PowerState, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.power, nil
}

// SendMorse transmits a Morse string via C_SEND_CW (fire-and-forget).
func (r *Rig) SendMorse(s string) error {
	if s == "" {
		return errors.New("rig: empty morse string")
	}
	data := []byte(s)
	ack, _, err := r.send(civ.C_SEND_CW, civ.SNone, data, false)
	if !ack || err != nil {
		return rigErr("send_morse", ack, err)
	}
	return nil
}

// SendDTMF is not supported over IC-910 CAT (no DTMF command in its table).
func (r *Rig) SendDTMF(d string) error { return ErrNotImplemented }

// Reset has no CI-V equivalent on the IC-910; callers should use SetPower or a
// manual reset. Returns ErrNotImplemented so surfaces map it to ENIMPL (-4).
func (r *Rig) Reset() error { return ErrNotImplemented }
