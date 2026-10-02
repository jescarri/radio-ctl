package store

import (
	"errors"
	"sort"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
)

// Presets exposes the store through the preset.Source interface, so the
// original /api/v1/presets endpoints keep working on top of the database.
// Repeaters and simplex channels map one-to-one; every satellite transponder
// is a satellite preset tuned to the centre of its passband, named after the
// satellite ("SO-50"), or "RS-44 (Linear)" when it has several transponders.
func (s *Store) Presets() preset.Source { return presetView{s} }

type presetView struct{ s *Store }

// TransponderPreset converts a transponder to a satellite preset tuned to
// downlinkHz (0 = passband centre).
func TransponderPreset(sat Satellite, t Transponder, downlinkHz uint64) preset.Preset {
	up, down := t.Tune(downlinkHz)
	name := sat.Name
	if len(sat.Transponders) > 1 {
		name = sat.Name + " (" + t.Name + ")"
	}
	if len(name) > 64 { // both names can be 64 long; the preset name must fit too
		name = strings.TrimSpace(name[:63]) + ")"
	}
	if t.SameBand() {
		// One receiver out of satellite mode: receive on the downlink and
		// transmit through the duplex offset.
		r := &preset.Repeater{OutputHz: down, Shift: "none", ToneMode: "none", Band: t.DownlinkBand()}
		switch {
		case up > down:
			r.Shift, r.OffsetHz = "+", int(up-down)
		case up < down:
			r.Shift, r.OffsetHz = "-", int(down-up)
		}
		if t.ToneHz != 0 {
			r.ToneMode, r.ToneHz = "tone", t.ToneHz
		}
		return preset.Preset{Name: name, Kind: preset.KindRepeater, Description: sat.Notes, Repeater: r}
	}
	return preset.Preset{
		Name: name, Kind: preset.KindSatellite, Description: sat.Notes,
		Satellite: &preset.Satellite{
			UplinkHz: up, UplinkMode: t.UplinkMode, DownlinkHz: down, DownlinkMode: t.DownlinkMode,
			UplinkToneHz: t.ToneHz, UplinkBand: t.UplinkBand, Inverting: t.Type == TypeLinearInverting,
		},
	}
}

func repeaterPreset(r Repeater) preset.Preset {
	return preset.Preset{Name: r.Name, Kind: preset.KindRepeater, Description: r.Notes,
		Repeater: &preset.Repeater{OutputHz: r.OutputHz, Shift: r.Shift, OffsetHz: r.OffsetHz,
			ToneMode: r.ToneMode, ToneHz: r.ToneHz, Band: r.Band, Narrow: r.Narrow, Memory: r.Memory}}
}

func simplexPreset(x Simplex) preset.Preset {
	return preset.Preset{Name: x.Name, Kind: preset.KindSimplex, Description: x.Notes,
		Simplex: &preset.Simplex{FreqHz: x.FreqHz, Mode: x.Mode, Band: x.Band, Memory: x.Memory}}
}

func (v presetView) List() []preset.Preset {
	var out []preset.Preset
	if rs, err := v.s.Repeaters(); err == nil {
		for _, r := range rs {
			out = append(out, repeaterPreset(r))
		}
	}
	if xs, err := v.s.SimplexChannels(); err == nil {
		for _, x := range xs {
			out = append(out, simplexPreset(x))
		}
	}
	if sats, err := v.s.Satellites(); err == nil {
		for _, sat := range sats {
			for _, t := range sat.Transponders {
				out = append(out, TransponderPreset(sat, t, 0))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (v presetView) Get(name string) (preset.Preset, bool) {
	for _, p := range v.List() {
		if p.Name == name {
			return p, true
		}
	}
	return preset.Preset{}, false
}

func (v presetView) Put(p preset.Preset) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if existing, ok := v.Get(p.Name); ok && existing.Kind != p.Kind {
		return invalid("%q is already used by a %s", p.Name, existing.Kind)
	}
	switch p.Kind {
	case preset.KindRepeater:
		c := p.Repeater
		rep := Repeater{Name: p.Name, OutputHz: c.OutputHz, Shift: c.Shift, OffsetHz: c.OffsetHz, ToneMode: c.ToneMode,
			ToneHz: c.ToneHz, Band: c.Band, Narrow: c.Narrow, Memory: c.Memory, Notes: p.Description}
		if old, err := v.s.RepeaterByName(p.Name); err == nil {
			rep.Callsign, rep.Location = old.Callsign, old.Location
			_, err = v.s.UpdateRepeater(old.ID, rep)
			return err
		}
		_, err := v.s.CreateRepeater(rep)
		return err
	case preset.KindSimplex:
		c := p.Simplex
		x := Simplex{Name: p.Name, FreqHz: c.FreqHz, Mode: c.Mode, Band: c.Band, Memory: c.Memory, Notes: p.Description}
		if old, err := v.s.SimplexByName(p.Name); err == nil {
			_, err = v.s.UpdateSimplex(old.ID, x)
			return err
		}
		_, err := v.s.CreateSimplex(x)
		return err
	default:
		sat := satelliteFromPreset(p)
		if old, err := v.s.SatelliteByName(p.Name); err == nil {
			sat.NoradID, sat.Status = old.NoradID, old.Status
			_, err = v.s.UpdateSatellite(old.ID, sat)
			return err
		}
		_, err := v.s.CreateSatellite(sat)
		return err
	}
}

func (v presetView) Delete(name string) (bool, error) {
	p, ok := v.Get(name)
	if !ok {
		return false, nil
	}
	switch p.Kind {
	case preset.KindRepeater:
		r, err := v.s.RepeaterByName(name)
		if err != nil {
			return false, err
		}
		return true, v.s.DeleteRepeater(r.ID)
	case preset.KindSimplex:
		x, err := v.s.SimplexByName(name)
		if err != nil {
			return false, err
		}
		return true, v.s.DeleteSimplex(x.ID)
	}
	sats, err := v.s.Satellites()
	if err != nil {
		return false, err
	}
	for _, sat := range sats {
		for _, t := range sat.Transponders {
			if TransponderPreset(sat, t, 0).Name != name {
				continue
			}
			if len(sat.Transponders) == 1 {
				return true, v.s.DeleteSatellite(sat.ID)
			}
			_, err := v.s.DeleteTransponder(sat.ID, t.ID)
			return true, err
		}
	}
	return false, errors.New("store: preset vanished during delete")
}
