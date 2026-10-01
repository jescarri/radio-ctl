// Package preset implements operating presets: named, reusable radio setups
// for repeater, satellite and simplex work. A preset is plain JSON so it can
// be edited by hand, shared, or managed through the HTTP API, and applying one
// is a single atomic rig operation (no other client can interleave commands).
package preset

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Kinds of preset.
const (
	KindRepeater  = "repeater"
	KindSatellite = "satellite"
	KindSimplex   = "simplex"
)

// Preset is one named radio setup. Exactly one of Repeater, Satellite or
// Simplex is set, matching Kind.
type Preset struct {
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Description string     `json:"description,omitempty"`
	Repeater    *Repeater  `json:"repeater,omitempty"`
	Satellite   *Satellite `json:"satellite,omitempty"`
	Simplex     *Simplex   `json:"simplex,omitempty"`
}

// Repeater configures duplex FM repeater operation on one band.
type Repeater struct {
	// OutputHz is the repeater's output — the frequency you listen on.
	OutputHz uint64 `json:"output_hz"`
	// Shift is "+", "-" or "none". OffsetHz is the size of the split.
	Shift    string `json:"shift"`
	OffsetHz int    `json:"offset_hz"`
	// ToneMode is "none", "tone" (CTCSS encode) or "tsql" (encode + tone
	// squelch). ToneHz is the CTCSS tone, e.g. 88.5.
	ToneMode string  `json:"tone_mode"`
	ToneHz   float64 `json:"tone_hz,omitempty"`
	// Band is "Main" (default) or "Sub".
	Band string `json:"band,omitempty"`
	// Narrow selects the 6 kHz FM filter.
	Narrow bool `json:"narrow,omitempty"`
	// Memory, when 1-99, also stores the setup in that memory channel.
	Memory int `json:"memory,omitempty"`
}

// Satellite configures IC-910 satellite mode: uplink and downlink on the two
// receivers, tracked together by the radio.
type Satellite struct {
	// UplinkHz 0 makes a receive-only setup (a beacon): only the downlink
	// receiver is tuned and satellite mode is left as it is.
	UplinkHz     uint64  `json:"uplink_hz"`
	UplinkMode   string  `json:"uplink_mode"`
	DownlinkHz   uint64  `json:"downlink_hz"`
	DownlinkMode string  `json:"downlink_mode"`
	UplinkToneHz float64 `json:"uplink_tone_hz,omitempty"`
	// UplinkBand is the receiver that transmits in satellite mode: "Sub"
	// (default — what Hamlib assumes for the IC-910 family) or "Main". Check
	// which band shows the TX indicator on your radio and set it accordingly.
	UplinkBand string `json:"uplink_band,omitempty"`
	// Inverting is informational for Doppler tools (linear transponders
	// where uplink LSB maps to downlink USB).
	Inverting bool `json:"inverting,omitempty"`
}

// Simplex configures a single frequency.
type Simplex struct {
	FreqHz uint64 `json:"freq_hz"`
	Mode   string `json:"mode"`
	Band   string `json:"band,omitempty"`
	Memory int    `json:"memory,omitempty"`
}

var validName = func(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c == '-' || c == '_' || c == '.' || c == ' ' || c == '(' || c == ')' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func band(s string, def rig.VFO) (rig.VFO, error) {
	switch strings.ToLower(s) {
	case "":
		return def, nil
	case "main":
		return rig.VFOMain, nil
	case "sub":
		return rig.VFOSub, nil
	}
	return 0, fmt.Errorf("band must be Main or Sub, got %q", s)
}

func mode(s string) (rig.Mode, error) {
	m, ok := rig.ParseMode(strings.ToUpper(s))
	if !ok || m == civ.ModeRTTY {
		return 0, fmt.Errorf("mode must be USB, LSB, CW or FM, got %q", s)
	}
	return m, nil
}

func tenths(hz float64) (int, error) {
	t := int(math.Round(hz * 10))
	for _, v := range rig.CTCSSTones {
		if v == t {
			return t, nil
		}
	}
	return 0, fmt.Errorf("%.1f Hz is not a standard CTCSS tone", hz)
}

// Validate checks a preset without touching the radio.
func (p *Preset) Validate() error {
	if !validName(p.Name) {
		return errors.New("name must be 1-64 characters of letters, digits, space, '-', '_', '.', '(' or ')'")
	}
	set := 0
	for _, b := range []bool{p.Repeater != nil, p.Satellite != nil, p.Simplex != nil} {
		if b {
			set++
		}
	}
	if set != 1 {
		return errors.New("exactly one of repeater, satellite or simplex must be set")
	}
	switch p.Kind {
	case KindRepeater:
		r := p.Repeater
		if r == nil {
			return errors.New("kind repeater needs a repeater block")
		}
		if !rig.InRxRange(r.OutputHz) {
			return fmt.Errorf("output_hz %d is outside the IC-910 bands", r.OutputHz)
		}
		if r.Shift != "+" && r.Shift != "-" && r.Shift != "none" {
			return errors.New(`shift must be "+", "-" or "none"`)
		}
		if r.OffsetHz < 0 || r.OffsetHz > 99_999_900 {
			return errors.New("offset_hz out of range")
		}
		switch r.ToneMode {
		case "none", "":
		case "tone", "tsql":
			if _, err := tenths(r.ToneHz); err != nil {
				return err
			}
		default:
			return errors.New(`tone_mode must be "none", "tone" or "tsql"`)
		}
		if _, err := band(r.Band, rig.VFOMain); err != nil {
			return err
		}
		if r.Memory < 0 || r.Memory > rig.MemLast {
			return errors.New("memory must be 1-99 (0 = do not store)")
		}
	case KindSatellite:
		s := p.Satellite
		if s == nil {
			return errors.New("kind satellite needs a satellite block")
		}
		if s.UplinkHz == 0 {
			if !rig.InRxRange(s.DownlinkHz) {
				return errors.New("downlink_hz must be inside the IC-910 bands")
			}
			if _, err := mode(s.DownlinkMode); err != nil {
				return fmt.Errorf("downlink_mode: %w", err)
			}
			if s.UplinkToneHz != 0 {
				return errors.New("a receive-only setup has no uplink tone")
			}
			_, err := band(s.UplinkBand, rig.VFOSub)
			return err
		}
		if !rig.InRxRange(s.UplinkHz) || !rig.InRxRange(s.DownlinkHz) {
			return errors.New("uplink_hz and downlink_hz must be inside the IC-910 bands")
		}
		if s.UplinkHz/100_000_000 == s.DownlinkHz/100_000_000 {
			return errors.New("uplink and downlink must be on different bands (the IC-910 has one receiver per band)")
		}
		if _, err := mode(s.UplinkMode); err != nil {
			return fmt.Errorf("uplink_mode: %w", err)
		}
		if _, err := mode(s.DownlinkMode); err != nil {
			return fmt.Errorf("downlink_mode: %w", err)
		}
		if s.UplinkToneHz != 0 {
			if _, err := tenths(s.UplinkToneHz); err != nil {
				return err
			}
		}
		if _, err := band(s.UplinkBand, rig.VFOSub); err != nil {
			return err
		}
	case KindSimplex:
		s := p.Simplex
		if s == nil {
			return errors.New("kind simplex needs a simplex block")
		}
		if !rig.InRxRange(s.FreqHz) {
			return fmt.Errorf("freq_hz %d is outside the IC-910 bands", s.FreqHz)
		}
		if _, err := mode(s.Mode); err != nil {
			return err
		}
		if _, err := band(s.Band, rig.VFOMain); err != nil {
			return err
		}
		if s.Memory < 0 || s.Memory > rig.MemLast {
			return errors.New("memory must be 1-99 (0 = do not store)")
		}
	default:
		return fmt.Errorf("kind must be %q, %q or %q", KindRepeater, KindSatellite, KindSimplex)
	}
	return nil
}

// Apply configures the radio. It runs as one operation on the rig (atomic
// with respect to rigctld and API clients). Step records what was done, in
// order, for the API response.
func (p *Preset) Apply(r *rig.Rig) ([]string, error) {
	if err := p.Validate(); err != nil {
		return nil, &rig.Error{Code: rig.EINVAL, Op: "preset", Msg: err.Error()}
	}
	var steps []string
	step := func(desc string, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", desc, err)
		}
		steps = append(steps, desc)
		return nil
	}
	err := r.Do(func(s *rig.Session) error {
		switch p.Kind {
		case KindRepeater:
			return applyRepeater(s, p.Repeater, step)
		case KindSatellite:
			return applySatellite(s, p.Satellite, step)
		default:
			return applySimplex(s, p.Simplex, step)
		}
	})
	if err == nil {
		r.Bus().Publish(rig.Event{Kind: rig.EventPreset, Name: p.Name, Text: p.Kind, Source: "cat"})
	}
	return steps, err
}

type stepFn func(desc string, err error) error

func leaveSatMode(s *rig.Session, step stepFn) error {
	on, err := s.GetFunc(rig.VFOCurr, "SATMODE")
	if err != nil || !on {
		return err
	}
	return step("satellite mode off", s.SetFunc(rig.VFOCurr, "SATMODE", false))
}

func applyRepeater(s *rig.Session, c *Repeater, step stepFn) error {
	b, _ := band(c.Band, rig.VFOMain)
	if err := leaveSatMode(s, step); err != nil {
		return err
	}
	if err := step("select "+b.String(), s.SetVFO(b)); err != nil {
		return err
	}
	if err := step(fmt.Sprintf("frequency %.4f MHz", float64(c.OutputHz)/1e6), s.SetFreq(rig.VFOCurr, c.OutputHz)); err != nil {
		return err
	}
	width := rig.PassbandNormal
	if c.Narrow {
		width = rig.PassbandNarrowFor(civ.ModeFM)
	}
	if err := step("mode FM", s.SetMode(rig.VFOCurr, civ.ModeFM, width)); err != nil {
		return err
	}
	shift := rig.ShiftNone
	switch c.Shift {
	case "+":
		shift = rig.ShiftPlus
	case "-":
		shift = rig.ShiftMinus
	}
	if err := step("duplex "+shift.String(), s.SetRptrShift(rig.VFOCurr, shift)); err != nil {
		return err
	}
	if shift != rig.ShiftNone {
		if err := step(fmt.Sprintf("offset %.3f MHz", float64(c.OffsetHz)/1e6), s.SetRptrOffs(rig.VFOCurr, c.OffsetHz)); err != nil {
			return err
		}
	}
	tone := c.ToneMode == "tone" || c.ToneMode == "tsql"
	if tone {
		t, _ := tenths(c.ToneHz)
		if err := step(fmt.Sprintf("CTCSS %.1f Hz", c.ToneHz), s.SetCTCSSTone(rig.VFOCurr, t)); err != nil {
			return err
		}
		if c.ToneMode == "tsql" {
			if err := step("tone squelch tone", s.SetCTCSSSql(rig.VFOCurr, t)); err != nil {
				return err
			}
		}
	}
	if err := step("tone encoder "+onOff(tone), s.SetFunc(rig.VFOCurr, "TONE", tone)); err != nil {
		return err
	}
	if err := step("tone squelch "+onOff(c.ToneMode == "tsql"), s.SetFunc(rig.VFOCurr, "TSQL", c.ToneMode == "tsql")); err != nil {
		return err
	}
	if c.Memory > 0 {
		return step(fmt.Sprintf("stored in memory %d", c.Memory), s.WriteMemory(rig.VFOCurr, c.Memory))
	}
	return nil
}

func applySatellite(s *rig.Session, c *Satellite, step stepFn) error {
	up, _ := band(c.UplinkBand, rig.VFOSub)
	down := rig.VFOMain
	if up == rig.VFOMain {
		down = rig.VFOSub
	}
	downMode, _ := mode(c.DownlinkMode)
	if c.UplinkHz == 0 { // receive only: just the downlink receiver
		if err := step("receive band "+down.String(), s.SetVFO(down)); err != nil {
			return err
		}
		if err := step(fmt.Sprintf("receive %.4f MHz", float64(c.DownlinkHz)/1e6), s.SetFreq(rig.VFOCurr, c.DownlinkHz)); err != nil {
			return err
		}
		return step("receive mode "+rig.ModeName(downMode), s.SetMode(rig.VFOCurr, downMode, rig.PassbandNormal))
	}
	upMode, _ := mode(c.UplinkMode)
	if err := step("satellite mode on", s.SetFunc(rig.VFOCurr, "SATMODE", true)); err != nil {
		return err
	}
	if err := step("uplink band "+up.String(), s.SetVFO(up)); err != nil {
		return err
	}
	if err := step(fmt.Sprintf("uplink %.4f MHz", float64(c.UplinkHz)/1e6), s.SetFreq(rig.VFOCurr, c.UplinkHz)); err != nil {
		return err
	}
	if err := step("uplink mode "+rig.ModeName(upMode), s.SetMode(rig.VFOCurr, upMode, rig.PassbandNormal)); err != nil {
		return err
	}
	if c.UplinkToneHz != 0 {
		t, _ := tenths(c.UplinkToneHz)
		if err := step(fmt.Sprintf("uplink CTCSS %.1f Hz", c.UplinkToneHz), s.SetCTCSSTone(rig.VFOCurr, t)); err != nil {
			return err
		}
	}
	if err := step("uplink tone "+onOff(c.UplinkToneHz != 0), s.SetFunc(rig.VFOCurr, "TONE", c.UplinkToneHz != 0)); err != nil {
		return err
	}
	if err := step("downlink band "+down.String(), s.SetVFO(down)); err != nil {
		return err
	}
	if err := step(fmt.Sprintf("downlink %.4f MHz", float64(c.DownlinkHz)/1e6), s.SetFreq(rig.VFOCurr, c.DownlinkHz)); err != nil {
		return err
	}
	return step("downlink mode "+rig.ModeName(downMode), s.SetMode(rig.VFOCurr, downMode, rig.PassbandNormal))
}

func applySimplex(s *rig.Session, c *Simplex, step stepFn) error {
	b, _ := band(c.Band, rig.VFOMain)
	m, _ := mode(c.Mode)
	if err := leaveSatMode(s, step); err != nil {
		return err
	}
	if err := step("select "+b.String(), s.SetVFO(b)); err != nil {
		return err
	}
	if err := step(fmt.Sprintf("frequency %.4f MHz", float64(c.FreqHz)/1e6), s.SetFreq(rig.VFOCurr, c.FreqHz)); err != nil {
		return err
	}
	if err := step("mode "+rig.ModeName(m), s.SetMode(rig.VFOCurr, m, rig.PassbandNormal)); err != nil {
		return err
	}
	if m == civ.ModeFM {
		if err := step("duplex off", s.SetRptrShift(rig.VFOCurr, rig.ShiftNone)); err != nil {
			return err
		}
	}
	if c.Memory > 0 {
		return step(fmt.Sprintf("stored in memory %d", c.Memory), s.WriteMemory(rig.VFOCurr, c.Memory))
	}
	return nil
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// Source is where presets come from: the JSON file Store, or the SQLite
// store's preset view.
type Source interface {
	List() []Preset
	Get(name string) (Preset, bool)
	Put(p Preset) error
	Delete(name string) (bool, error)
}

var _ Source = (*Store)(nil)

// Store is a set of presets persisted as a JSON file.
type Store struct {
	mu      sync.RWMutex
	path    string
	presets map[string]Preset
}

// Load reads the store at path. A missing file yields the built-in examples
// (not written until the first change).
func Load(path string) (*Store, error) {
	st := &Store{path: path, presets: map[string]Preset{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || path == "" {
		for _, p := range Examples() {
			st.presets[p.Name] = p
		}
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Preset
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("presets %s: %w", path, err)
	}
	for _, p := range list {
		if err := p.Validate(); err != nil {
			return nil, fmt.Errorf("preset %q: %w", p.Name, err)
		}
		st.presets[p.Name] = p
	}
	return st, nil
}

// List returns the presets sorted by name.
func (s *Store) List() []Preset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Preset, 0, len(s.presets))
	for _, p := range s.presets {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns a preset by name.
func (s *Store) Get(name string) (Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.presets[name]
	return p, ok
}

// Put validates, stores and persists a preset.
func (s *Store) Put(p Preset) error {
	if err := p.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presets[p.Name] = p
	return s.saveLocked()
}

// Delete removes a preset; false when it did not exist.
func (s *Store) Delete(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.presets[name]; !ok {
		return false, nil
	}
	delete(s.presets, name)
	return true, s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil // in-memory store
	}
	list := make([]Preset, 0, len(s.presets))
	for _, p := range s.presets {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Examples are the presets offered when no presets file exists yet. The
// repeater entry is the setup the radio held during commissioning; the
// satellites are common FM and linear birds (verify current frequencies with
// AMSAT before a pass).
func Examples() []Preset {
	return []Preset{
		{
			Name: "local-146.940", Kind: KindRepeater,
			Description: "2 m repeater 146.940 MHz, -600 kHz, 88.5 Hz tone",
			Repeater:    &Repeater{OutputHz: 146_940_000, Shift: "-", OffsetHz: 600_000, ToneMode: "tone", ToneHz: 88.5},
		},
		{
			Name: "2m-calling", Kind: KindSimplex,
			Description: "2 m FM simplex calling frequency",
			Simplex:     &Simplex{FreqHz: 146_520_000, Mode: "FM"},
		},
		{
			Name: "ISS-FM", Kind: KindSatellite,
			Description: "ISS cross-band FM repeater: up 145.990 MHz (67.0 Hz), down 437.800 MHz",
			Satellite:   &Satellite{UplinkHz: 145_990_000, UplinkMode: "FM", UplinkToneHz: 67.0, DownlinkHz: 437_800_000, DownlinkMode: "FM"},
		},
		{
			Name: "SO-50", Kind: KindSatellite,
			Description: "SO-50 FM: up 145.850 MHz (67.0 Hz), down 436.795 MHz",
			Satellite:   &Satellite{UplinkHz: 145_850_000, UplinkMode: "FM", UplinkToneHz: 67.0, DownlinkHz: 436_795_000, DownlinkMode: "FM"},
		},
		{
			Name: "RS-44", Kind: KindSatellite,
			Description: "RS-44 linear, inverting: up 145.965 MHz LSB, down 435.640 MHz USB (passband centre)",
			Satellite:   &Satellite{UplinkHz: 145_965_000, UplinkMode: "LSB", DownlinkHz: 435_640_000, DownlinkMode: "USB", Inverting: true},
		},
	}
}
