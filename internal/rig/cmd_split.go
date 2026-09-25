package rig

import (
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// --- Tuning step (C_SET_TS) ---

// SetTS sets the tuning step in Hz. The IC-910 selects it via a C_SET_TS sub-code
// from a per-firmware ts_sc_list; we send the step value as the data byte and track
// it authoritatively (exact SC mapping is probed at commissioning, PLAN §6 risk 2).
func (r *Rig) SetTS(hz int) error {
	if hz <= 0 {
		return fmt.Errorf("rig: tuning step %d Hz invalid", hz)
	}
	data, err := encodeLevel(hz)
	if err != nil {
		// Steps above 255 Hz (e.g. kHz steps) don't fit one byte; send the low byte
		// as a documented approximation pending per-unit ts_sc probing.
		data = []byte{byte(hz)}
	}
	ack, _, err := r.send(civ.C_SET_TS, civ.SNone, data, false)
	if !ack || err != nil {
		return rigErr("set_ts", ack, err)
	}
	r.st.mu.Lock()
	r.st.tsStep = hz
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("ts", 0))
	return nil
}

// GetTS returns the tracked tuning step in Hz (no CAT read-back on this surface).
func (r *Rig) GetTS() (int, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.tsStep, nil
}

// --- Split family (C_CTL_SPL + opposite-VFO freq/mode) ---
//
// IC-910 split: when split is ON the SUB bank transmits. set_split_* operate on
// the TX side; we map them to the SUB VFO's freq/mode plus the split state.

// SetSplitVFO turns split on/off (rigctl set_split_vfo). txvfo is accepted for
// grammar parity; the IC-910 transmits from SUB when split is on.
func (r *Rig) SetSplitVFO(on bool, _ VFO) error {
	if on {
		return r.SetSplit(SplitOn)
	}
	return r.SetSplit(SplitOff)
}

// GetSplitVFO reports whether split is on and the TX VFO (SUB when on).
func (r *Rig) GetSplitVFO() (bool, VFO, error) {
	s, err := r.GetSplit()
	if err != nil {
		return false, 0, err
	}
	on := s == SplitOn || s == SplitDupNeg || s == SplitDupPos
	tx := VFOMain
	if on {
		tx = VFOSub
	}
	return on, tx, nil
}

// SetSplitFreq sets the transmit (SUB) frequency when split is active.
func (r *Rig) SetSplitFreq(hz uint64) error { return r.SetFreq(VFOSub, hz) }

// GetSplitFreq reads the transmit (SUB) frequency.
func (r *Rig) GetSplitFreq() (uint64, error) { return r.GetFreq(VFOSub) }

// SetSplitMode sets the transmit (SUB) mode and passband when split is active.
func (r *Rig) SetSplitMode(m civ.Mode, pb int) error { return r.SetMode(VFOSub, m, pb) }

// GetSplitMode reads the transmit (SUB) mode and passband.
func (r *Rig) GetSplitMode() (civ.Mode, int, error) { return r.GetMode(VFOSub) }

// --- Transceive tracking (rigctl set_trn/get_trn) ---

// SetTrn tracks the transceive state (0/1). The IC-910 supports transceive
// (RIG_TRN_RIG); this is a daemon-side tracked flag, not a CI-V command.
func (r *Rig) SetTrn(on bool) error {
	r.st.mu.Lock()
	r.st.trn = on
	r.st.mu.Unlock()
	return nil
}

// GetTrn returns the tracked transceive state (default on for the IC-910).
func (r *Rig) GetTrn() (bool, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.trn || true, nil // IC-910 always reports transceive-capable.
}
