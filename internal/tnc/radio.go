package tnc

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// The radio side of a TNC profile. The IC-910 transmits on MAIN (the only
// band whose DATA socket has DATA IN) unless satellite mode is on, and MAIN
// and SUB are always on different bands. For terrestrial profiles the TNC
// sets the radio up when it starts: satellite mode off, MAIN on the profile
// frequency in FM, simplex, no tone; SUB optionally on a frequency of
// another band. Satellite profiles leave the radio to the Doppler tracker.

// Frequencies are a profile's operator-set frequencies (persisted per
// profile). 0 = keep what the radio is on.
type Frequencies struct {
	MainHz uint64 `json:"main_hz"`
	SubHz  uint64 `json:"sub_hz"`
}

// band classifies an IC-910 frequency (0 = outside its bands).
func band(hz uint64) int {
	switch {
	case hz >= 144_000_000 && hz <= 148_000_000:
		return 2
	case hz >= 430_000_000 && hz <= 450_000_000:
		return 70
	case hz >= 1_240_000_000 && hz <= 1_300_000_000:
		return 23
	}
	return 0
}

func mhz(hz uint64) string { return fmt.Sprintf("%.4f MHz", float64(hz)/1e6) }

// validateFreqs checks a profile's frequencies.
func validateFreqs(f Frequencies) error {
	if f.MainHz != 0 && band(f.MainHz) == 0 {
		return fmt.Errorf("tnc: MAIN %s is outside the IC-910's bands", mhz(f.MainHz))
	}
	if f.SubHz != 0 && band(f.SubHz) == 0 {
		return fmt.Errorf("tnc: SUB %s is outside the IC-910's bands", mhz(f.SubHz))
	}
	if f.MainHz != 0 && f.SubHz != 0 && band(f.MainHz) == band(f.SubHz) {
		return errors.New("tnc: MAIN and SUB must be on different bands (IC-910)")
	}
	return nil
}

// tuneRadio applies a terrestrial profile's radio setup.
func (s *Service) tuneRadio(f Frequencies) error {
	if err := validateFreqs(f); err != nil {
		return err
	}
	fm := rig.Mode(civ.ModeFM)
	return s.cfg.Rig.Do(func(sess *rig.Session) error {
		step := func(what string, err error) error {
			if err != nil {
				return fmt.Errorf("tnc: radio setup (%s): %w", what, err)
			}
			return nil
		}
		if s.cfg.Rig.Snapshot().SatMode {
			if err := step("satellite mode off", sess.SetFunc(rig.VFOCurr, "SATMODE", false)); err != nil {
				return err
			}
		}
		if f.MainHz != 0 {
			if err := step("MAIN frequency", sess.SetFreq(rig.VFOMain, f.MainHz)); err != nil {
				return err
			}
		}
		for _, x := range []struct {
			what string
			err  func() error
		}{
			{"MAIN FM", func() error { return sess.SetMode(rig.VFOMain, fm, 0) }},
			{"MAIN simplex", func() error { return sess.SetRptrShift(rig.VFOMain, rig.ShiftNone) }},
			{"MAIN tone off", func() error { return sess.SetFunc(rig.VFOMain, "TONE", false) }},
			{"MAIN tone squelch off", func() error { return sess.SetFunc(rig.VFOMain, "TSQL", false) }},
		} {
			if err := step(x.what, x.err()); err != nil {
				return err
			}
		}
		if f.SubHz != 0 {
			if err := step("SUB frequency", sess.SetFreq(rig.VFOSub, f.SubHz)); err != nil {
				return err
			}
			if err := step("SUB FM", sess.SetMode(rig.VFOSub, fm, 0)); err != nil {
				return err
			}
		}
		// MAIN selected: the front panel shows the band that transmits.
		return step("select MAIN", sess.SetVFO(rig.VFOMain))
	})
}

// RadioCheck lists what is wrong with the radio for the running profile
// (from the rig cache; no CI-V traffic).
func (s *Service) RadioCheck() []string {
	s.mu.Lock()
	p, f := s.profile, s.freqsLocked(s.profile.Name)
	s.mu.Unlock()
	snap := s.cfg.Rig.Snapshot()
	var out []string
	if p.Satellite {
		if s.cfg.TrackerActive == nil || !s.cfg.TrackerActive() {
			out = append(out, "start tracking the satellite on the Tracking page: the tracker sets satellite mode, both frequencies and Doppler")
		}
		return out
	}
	if snap.SatMode {
		out = append(out, "satellite mode is on: the radio would transmit on SUB")
	}
	m := snap.Bands["Main"]
	if f.MainHz != 0 && m.FreqHz != 0 && m.FreqHz != f.MainHz {
		out = append(out, fmt.Sprintf("MAIN is on %s, the profile uses %s", mhz(m.FreqHz), mhz(f.MainHz)))
	}
	if m.Mode != "" && m.Mode != "FM" {
		out = append(out, "MAIN is in "+m.Mode+": 1200 bps packet needs FM")
	}
	if m.Shift == "+" || m.Shift == "-" {
		out = append(out, "MAIN has a repeater offset ("+m.Shift+"): packets would go out on the repeater input")
	}
	if m.ToneOn || m.TSQLOn {
		out = append(out, "MAIN sends a CTCSS tone")
	}
	if f.SubHz != 0 {
		if sb := snap.Bands["Sub"]; sb.FreqHz != 0 && sb.FreqHz != f.SubHz {
			out = append(out, fmt.Sprintf("SUB is on %s, the profile uses %s", mhz(sb.FreqHz), mhz(f.SubHz)))
		}
	}
	return out
}

// freqsLocked returns a profile's frequencies (operator-set, else default).
func (s *Service) freqsLocked(profile string) Frequencies {
	if f, ok := s.settings.Freqs[profile]; ok {
		return f
	}
	if p, ok := ProfileByName(profile); ok {
		return p.Default
	}
	return Frequencies{}
}

// SetFrequencies stores a profile's frequencies and, when that profile is
// running, retunes the radio.
func (s *Service) SetFrequencies(profile string, f Frequencies) error {
	p, ok := ProfileByName(profile)
	if !ok {
		return fmt.Errorf("tnc: unknown profile %q", profile)
	}
	if p.Satellite {
		return errors.New("tnc: satellite profiles take their frequencies from the tracker")
	}
	if err := validateFreqs(f); err != nil {
		return err
	}
	s.mu.Lock()
	if s.settings.Freqs == nil {
		s.settings.Freqs = map[string]Frequencies{}
	}
	s.settings.Freqs[profile] = f
	running := s.settings.Enabled && s.profile.Name == profile
	s.mu.Unlock()
	s.saveSettings()
	if running {
		if err := s.tuneRadio(f); err != nil {
			return err
		}
	}
	s.publishState()
	return nil
}

// Tune applies the running profile's radio setup again.
func (s *Service) Tune() error {
	s.mu.Lock()
	p, f := s.profile, s.freqsLocked(s.profile.Name)
	s.mu.Unlock()
	if p.Satellite {
		return errors.New("tnc: satellite profiles are tuned by the tracker")
	}
	err := s.tuneRadio(f)
	s.publishState()
	return err
}
