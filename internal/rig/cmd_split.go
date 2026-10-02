package rig

import (
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Open runs the startup sequence of Hamlib's icom_rig_open against the radio:
// read the frequency (link check), read SATMODE (it changes how split and VFO
// selection work) and, unless readOnly, select the MAIN band so the current
// VFO is known (icom_set_default_vfo). It returns the first link error.
func (r *Rig) Open(readOnly bool) error {
	return r.Do(func(s *Session) error {
		if _, err := s.GetFreq(VFOCurr); err != nil {
			return err
		}
		if _, err := s.GetFunc(VFOCurr, "SATMODE"); err != nil && CodeOf(err) != ERJCTED {
			return err
		}
		if readOnly {
			return nil
		}
		return s.SetVFO(VFOMain)
	})
}

// --- split ------------------------------------------------------------------

// SetSplitVFO turns split on/off (rig_set_split_vfo → icom_set_split_vfo).
//
// On the IC-910 a Main/Sub split *is* satellite mode, and Hamlib maps it that
// way — which is what Gpredict relies on:
//   - TX Main/Sub while SATMODE is off: SATMODE is switched on instead of
//     sending the split command;
//   - TX A/B while SATMODE is on: SATMODE is switched off first;
//   - TX Main/Sub, SATMODE on, split on: already split, success.
//
// Otherwise the rx VFO is selected and C_CTL_SPL 00/01 is sent.
func (s *Session) SetSplitVFO(rx VFO, split Split, tx VFO) error {
	if split != SplitOff && split != SplitOn {
		return errf(EINVAL, "set_split_vfo", "split must be 0 or 1")
	}
	if tx == VFOCurr || tx == VFOTX || tx == VFONone {
		tx = otherVFO(s.r.st.currentVFO())
	}
	record := func() {
		s.r.st.update(func(st *state) { st.split, st.txVFO = split, tx })
		on := split == SplitOn
		s.r.bus.Publish(Event{Kind: EventSplit, On: &on, VFO: tx.String(), Source: "cat"})
	}
	sat, err := s.GetFunc(VFOCurr, "SATMODE")
	if err != nil {
		return err
	}
	mainSub := tx == VFOMain || tx == VFOSub
	switch {
	case mainSub && !sat:
		if err := s.SetFunc(VFOCurr, "SATMODE", true); err != nil {
			return err
		}
		record()
		return nil
	case (tx == VFOA || tx == VFOB) && sat:
		if err := s.SetFunc(VFOCurr, "SATMODE", false); err != nil {
			return err
		}
	case mainSub && sat && split == SplitOn:
		record()
		return nil
	}
	if cur := s.r.st.currentVFO(); rx != VFOCurr && rx != VFONone && rx != cur {
		if err := s.SetVFO(rx); err != nil {
			return err
		}
	}
	sub := civ.S_SPL_OFF
	if split == SplitOn {
		sub = civ.S_SPL_ON
	}
	if err := s.set("set_split_vfo", civ.C_CTL_SPL, sub, nil); err != nil {
		return err
	}
	record()
	return nil
}

// GetSplitVFO returns the split state and TX VFO. The IC-910 cannot report
// split (it NAKs the 0x0F query), so, like Hamlib's rig.c for a backend with
// no get_split_vfo, the cached values are returned.
func (r *Rig) GetSplitVFO() (Split, VFO) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.split, r.st.txVFO
}

// SetSplitFreq sets the transmit frequency: on the TX VFO (SUB in satellite
// mode) through a select/restore swap (icom_set_split_freq, no_xchg rigs).
func (s *Session) SetSplitFreq(hz uint64) error {
	s.ensureCurrent()
	return s.SetFreq(s.txVFO(), hz)
}

// GetSplitFreq reads the transmit frequency. Like Hamlib's IC-910 special case
// it first checks PTT and returns the cached value while transmitting.
func (s *Session) GetSplitFreq() (uint64, error) {
	tx := s.txVFO()
	if ptt, err := s.GetPTT(); err != nil {
		return 0, err
	} else if ptt {
		e, _ := s.r.st.cached(tx)
		return e.Freq, nil
	}
	s.ensureCurrent()
	return s.GetFreq(tx)
}

// SetSplitMode sets the transmit mode/passband on the TX VFO.
func (s *Session) SetSplitMode(m Mode, width int) error {
	s.ensureCurrent()
	return s.SetMode(s.txVFO(), m, width)
}

// GetSplitMode reads the transmit mode/passband from the TX VFO.
func (s *Session) GetSplitMode() (Mode, int, error) {
	s.ensureCurrent()
	return s.GetMode(s.txVFO())
}

// ensureCurrent selects the MAIN band when the current VFO is unknown, like
// icom_set_default_vfo, so a TX-VFO swap can be undone afterwards.
func (s *Session) ensureCurrent() {
	if s.r.st.currentVFO() == VFOCurr {
		_ = s.SetVFO(VFOMain)
	}
}

// --- tuning step --------------------------------------------------------------

// SetTS selects a tuning step (icom_set_ts: C_SET_TS with the
// ic910_ts_sc_list code). Steps not in the list are EINVAL.
func (s *Session) SetTS(hz int) error {
	for _, ts := range civ.TuningStepsIC910 {
		if ts.Hz == hz {
			if err := s.set("set_ts", civ.C_SET_TS, int(ts.Code), nil); err != nil {
				return err
			}
			s.r.st.update(func(st *state) { st.ts = hz })
			return nil
		}
	}
	return errf(EINVAL, "set_ts", "tuning step %d Hz not supported", hz)
}

// GetTS queries the tuning step. The IC-910 NAKs this query (ERJCTED), exactly
// what upstream rigctld reports; the API uses TuningStep for the cached value.
func (s *Session) GetTS() (int, error) {
	p, err := s.query("get_ts", civ.C_SET_TS, civ.SNone, 1)
	if err != nil {
		return 0, err
	}
	for _, ts := range civ.TuningStepsIC910 {
		if ts.Code == p[0] {
			return ts.Hz, nil
		}
	}
	return 0, errf(EPROTO, "get_ts", "unknown step code %02x", p[0])
}

// TuningStep returns the last step set through radio-ctl (0 when unknown).
func (r *Rig) TuningStep() int {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	if r.st.ts < 0 {
		return 0
	}
	return r.st.ts
}
