package rig

import (
	"errors"
	"time"
)

// Refresh re-reads everything the IC-910 can report over CAT for the current
// VFO without selecting another VFO (no display flicker, no writes, so it is
// safe in read-only mode). It is used at startup, by the API's
// /state?refresh=true, and after a WebSocket reconnect. Individual failures
// (features the radio NAKs) are collected, not fatal.
func (s *Session) Refresh() error {
	var errs []error
	keep := func(err error) {
		if err != nil && CodeOf(err) != ERJCTED {
			errs = append(errs, err)
		}
	}
	_, err := s.GetFreq(VFOCurr)
	keep(err)
	_, _, err = s.GetMode(VFOCurr)
	keep(err)
	_, err = s.GetPTT()
	keep(err)
	_, err = s.GetDCD()
	keep(err)
	_, err = s.GetRptrOffs(VFOCurr)
	keep(err)
	_, err = s.GetCTCSSTone(VFOCurr)
	keep(err)
	_, err = s.GetCTCSSSql(VFOCurr)
	keep(err)
	for _, l := range levelSpecs {
		if l.name == "RAWSTR" {
			continue
		}
		_, err = s.GetLevel(VFOCurr, l.name)
		keep(err)
	}
	for _, f := range funcSpecs {
		if f.get {
			_, err = s.GetFunc(VFOCurr, f.name)
			keep(err)
		}
	}
	_, err = s.GetAGC()
	keep(err)
	_, err = s.GetRITSelect()
	keep(err)
	return errors.Join(errs...)
}

// PollMeters reads the S-meter and squelch state and publishes them. It only
// runs when no other operation holds the rig (TryDo), so background polling
// never delays control commands.
func (r *Rig) PollMeters() (bool, error) {
	return r.TryDo(func(s *Session) error {
		v, err := s.GetLevel(VFOCurr, "RAWSTR")
		if err != nil {
			return err
		}
		db := rawToStrength(v.I)
		r.bus.Publish(Event{Kind: EventMeter, Name: "STRENGTH", Value: ptrF(float64(db)), Source: "radio"})
		r.bus.Publish(Event{Kind: EventMeter, Name: "RAWSTR", Value: ptrF(float64(v.I)), Source: "radio"})
		_, err = s.GetDCD()
		return err
	})
}

// StartMeterPolling polls meters every interval until stop is closed.
func (r *Rig) StartMeterPolling(interval time.Duration, stop <-chan struct{}) {
	if interval <= 0 {
		return
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if _, err := r.PollMeters(); err != nil {
					r.log.Debug("meter poll", "err", err)
				}
			}
		}
	}()
}

// RefreshAll is Refresh for both receivers: after the selected one it selects
// the other band, reads what its display shows (frequency, mode, offset,
// tones, tone switches) and selects the original VFO again — the same VFO
// swap Hamlib does for a non-targetable rig. In read-only mode, or while the
// selected band is unknown, only the current receiver is read.
func (s *Session) RefreshAll() error {
	err := s.Refresh()
	s.r.st.mu.RLock()
	band, cur := s.r.st.band, s.r.st.cur
	s.r.st.mu.RUnlock()
	if band != VFOMain && band != VFOSub {
		return err
	}
	other := VFOSub
	if band == VFOSub {
		other = VFOMain
	}
	if serr := s.SetVFO(other); serr != nil {
		if CodeOf(serr) == ERJCTED {
			return err // read-only: the other band cannot be selected
		}
		return errors.Join(err, serr)
	}
	for _, fn := range []func() error{
		func() error { _, e := s.GetFreq(VFOCurr); return e },
		func() error { _, _, e := s.GetMode(VFOCurr); return e },
		func() error { _, e := s.GetRptrOffs(VFOCurr); return e },
		func() error { _, e := s.GetCTCSSTone(VFOCurr); return e },
		func() error { _, e := s.GetCTCSSSql(VFOCurr); return e },
		func() error { _, e := s.GetFunc(VFOCurr, "TONE"); return e },
		func() error { _, e := s.GetFunc(VFOCurr, "TSQL"); return e },
	} {
		if e := fn(); e != nil && CodeOf(e) != ERJCTED {
			err = errors.Join(err, e)
		}
	}
	return errors.Join(err, s.SetVFO(cur))
}
