package store

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Transponder types.
const (
	TypeFM              = "fm"               // single uplink/downlink channel
	TypeLinear          = "linear"           // passband, uplink moves with downlink
	TypeLinearInverting = "linear_inverting" // passband, uplink moves against downlink
	TypeBeacon          = "beacon"           // receive only: one downlink (beacon, telemetry), no uplink
	// TypeSimplex is a half-duplex channel with uplink and downlink on the
	// same band (the ISS APRS digipeater on 145.825): one receiver, FM, the
	// transmit frequency set through the duplex offset.
	TypeSimplex = "simplex"
)

// Single reports whether the transponder has one downlink frequency (FM or a
// beacon) rather than a passband.
func (t *Transponder) Single() bool {
	return t.Type == TypeFM || t.Type == TypeBeacon || t.Type == TypeSimplex
}

// SameBand reports whether uplink and downlink share one receiver (a
// simplex channel), so the radio is not put in satellite mode.
func (t *Transponder) SameBand() bool { return t.Type == TypeSimplex }

// ReceiveOnly reports whether the transponder has no uplink.
func (t *Transponder) ReceiveOnly() bool { return t.Type == TypeBeacon }

// Satellite is one catalog entry with its transponders.
type Satellite struct {
	ID       int64  `json:"id" yaml:"-"`
	Name     string `json:"name" yaml:"name"`
	NoradID  int    `json:"norad_id,omitempty" yaml:"norad_id,omitempty"`
	Status   string `json:"status" yaml:"status,omitempty"` // active, inactive, unknown
	Notes    string `json:"notes,omitempty" yaml:"notes,omitempty"`
	Favorite bool   `json:"favorite,omitempty" yaml:"favorite,omitempty"`
	// Source is where the entry came from: "manual" (created by hand),
	// "satnogs" (added from the SatNOGS catalog; catalog syncs keep it up to
	// date) or "edited" (from SatNOGS, then changed by hand; syncs leave it
	// alone).
	Source       string        `json:"source,omitempty" yaml:"source,omitempty"`
	Transponders []Transponder `json:"transponders" yaml:"transponders"`
}

// Tone sources (Transponder.ToneSource).
const (
	ToneFromSatnogs = "satnogs"
	ToneManual      = "manual"
)

// Satellite sources.
const (
	SourceManual  = "manual"
	SourceSatnogs = "satnogs"
	SourceEdited  = "edited"
)

// Transponder is one uplink/downlink pair. For FM the low and high edges are
// equal (high may be omitted).
type Transponder struct {
	ID             int64   `json:"id" yaml:"-"`
	Name           string  `json:"name" yaml:"name"`
	Type           string  `json:"type" yaml:"type"`
	UplinkLowHz    uint64  `json:"uplink_low_hz" yaml:"uplink_low_hz"`
	UplinkHighHz   uint64  `json:"uplink_high_hz,omitempty" yaml:"uplink_high_hz,omitempty"`
	DownlinkLowHz  uint64  `json:"downlink_low_hz" yaml:"downlink_low_hz"`
	DownlinkHighHz uint64  `json:"downlink_high_hz,omitempty" yaml:"downlink_high_hz,omitempty"`
	UplinkMode     string  `json:"uplink_mode" yaml:"uplink_mode"`
	DownlinkMode   string  `json:"downlink_mode" yaml:"downlink_mode"`
	ToneHz         float64 `json:"tone_hz,omitempty" yaml:"tone_hz,omitempty"`
	// ToneSource says where ToneHz comes from: "satnogs" (read from the
	// SatNOGS transmitter description — with ToneHz 0 it means SatNOGS states
	// that no tone is needed), "manual" (entered by hand), or "" (unknown:
	// no tone recorded).
	ToneSource string `json:"tone_source,omitempty" yaml:"tone_source,omitempty"`
	// UplinkBand is the IC-910 receiver that transmits in satellite mode:
	// "Sub" (default) or "Main".
	UplinkBand string `json:"uplink_band,omitempty" yaml:"uplink_band,omitempty"`
	Notes      string `json:"notes,omitempty" yaml:"notes,omitempty"`
	// SatnogsUUID links the transponder to its SatNOGS DB transmitter.
	SatnogsUUID string `json:"satnogs_uuid,omitempty" yaml:"satnogs_uuid,omitempty"`
}

// Repeater is one FM repeater.
type Repeater struct {
	ID       int64   `json:"id" yaml:"-"`
	Name     string  `json:"name" yaml:"name"`
	Callsign string  `json:"callsign,omitempty" yaml:"callsign,omitempty"`
	OutputHz uint64  `json:"output_hz" yaml:"output_hz"`
	Shift    string  `json:"shift" yaml:"shift"` // "+", "-", "none"
	OffsetHz int     `json:"offset_hz" yaml:"offset_hz"`
	ToneMode string  `json:"tone_mode" yaml:"tone_mode"` // none, tone, tsql
	ToneHz   float64 `json:"tone_hz,omitempty" yaml:"tone_hz,omitempty"`
	Band     string  `json:"band,omitempty" yaml:"band,omitempty"` // Main (default) or Sub
	Narrow   bool    `json:"narrow,omitempty" yaml:"narrow,omitempty"`
	Memory   int     `json:"memory,omitempty" yaml:"memory,omitempty"`
	Location string  `json:"location,omitempty" yaml:"location,omitempty"`
	Notes    string  `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// Simplex is one simplex frequency.
type Simplex struct {
	ID     int64  `json:"id" yaml:"-"`
	Name   string `json:"name" yaml:"name"`
	FreqHz uint64 `json:"freq_hz" yaml:"freq_hz"`
	Mode   string `json:"mode" yaml:"mode"`
	Band   string `json:"band,omitempty" yaml:"band,omitempty"`
	Memory int    `json:"memory,omitempty" yaml:"memory,omitempty"`
	Notes  string `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// ErrNotFound is returned for unknown IDs or names.
var ErrNotFound = errors.New("store: not found")

// ValidationError is a user-facing validation failure.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

func validName(s string) bool {
	if strings.TrimSpace(s) == "" || len(s) > 64 || strings.TrimSpace(s) != s {
		return false
	}
	for _, c := range s {
		if !(strings.ContainsRune("-_. ()+,&", c) || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func validMode(m string) bool {
	switch m {
	case "USB", "LSB", "CW", "FM":
		return true
	}
	return false
}

func validTone(hz float64) bool {
	t := int(math.Round(hz * 10))
	for _, v := range rig.CTCSSTones {
		if v == t && math.Abs(hz*10-float64(t)) < 0.01 {
			return true
		}
	}
	return false
}

func validBand(b string) bool { return b == "" || b == "Main" || b == "Sub" }

func bandOf(hz uint64) uint64 { return hz / 100_000_000 }

// Normalize fills defaults and validates.
func (s *Satellite) Normalize() error {
	if !validName(s.Name) {
		return invalid("satellite name must be 1-64 characters of letters, digits, space, - _ . ( ) + , &")
	}
	switch s.Status {
	case "":
		s.Status = "active"
	case "active", "inactive", "unknown":
	default:
		return invalid("status must be active, inactive or unknown")
	}
	if s.NoradID < 0 {
		return invalid("norad_id must be positive")
	}
	switch s.Source {
	case "":
		s.Source = SourceManual
	case SourceManual, SourceSatnogs, SourceEdited:
	default:
		return invalid("source must be manual, satnogs or edited")
	}
	seen := map[string]bool{}
	for i := range s.Transponders {
		t := &s.Transponders[i]
		if err := t.Normalize(); err != nil {
			return invalid("transponder %q: %s", t.Name, err)
		}
		if seen[t.Name] {
			return invalid("duplicate transponder name %q", t.Name)
		}
		seen[t.Name] = true
	}
	return nil
}

// Normalize fills defaults and validates a transponder.
func (t *Transponder) Normalize() error {
	if !validName(t.Name) {
		return invalid("name must be 1-64 characters of letters, digits, space, - _ . ( ) + , &")
	}
	switch t.Type {
	case "":
		t.Type = TypeFM
	case TypeFM, TypeLinear, TypeLinearInverting, TypeBeacon, TypeSimplex:
	default:
		return invalid("type must be fm, simplex, linear, linear_inverting or beacon")
	}
	if t.Type == TypeBeacon {
		return t.normalizeBeacon()
	}
	if t.Type == TypeSimplex {
		return t.normalizeSimplex()
	}
	if t.UplinkHighHz == 0 {
		t.UplinkHighHz = t.UplinkLowHz
	}
	if t.DownlinkHighHz == 0 {
		t.DownlinkHighHz = t.DownlinkLowHz
	}
	for _, hz := range []uint64{t.UplinkLowHz, t.UplinkHighHz, t.DownlinkLowHz, t.DownlinkHighHz} {
		if !rig.InRxRange(hz) {
			return invalid("%d Hz is outside the IC-910 bands (144-148, 430-450, 1240-1300 MHz)", hz)
		}
	}
	if t.UplinkHighHz < t.UplinkLowHz || t.DownlinkHighHz < t.DownlinkLowHz {
		return invalid("high edge below low edge")
	}
	if bandOf(t.UplinkLowHz) != bandOf(t.UplinkHighHz) || bandOf(t.DownlinkLowHz) != bandOf(t.DownlinkHighHz) {
		return invalid("a passband must stay within one band")
	}
	if bandOf(t.UplinkLowHz) == bandOf(t.DownlinkLowHz) {
		return invalid("uplink and downlink must be on different bands (the IC-910 has one receiver per band)")
	}
	if t.Type == TypeFM && (t.UplinkHighHz != t.UplinkLowHz || t.DownlinkHighHz != t.DownlinkLowHz) {
		return invalid("an fm transponder has a single uplink and downlink frequency")
	}
	if t.Type != TypeFM && t.DownlinkHighHz == t.DownlinkLowHz {
		return invalid("a linear transponder needs a passband (downlink_high_hz > downlink_low_hz)")
	}
	if t.UplinkMode == "" && t.Type == TypeFM {
		t.UplinkMode = "FM"
	}
	if t.DownlinkMode == "" && t.Type == TypeFM {
		t.DownlinkMode = "FM"
	}
	t.UplinkMode, t.DownlinkMode = strings.ToUpper(t.UplinkMode), strings.ToUpper(t.DownlinkMode)
	if !validMode(t.UplinkMode) || !validMode(t.DownlinkMode) {
		return invalid("modes must be USB, LSB, CW or FM")
	}
	if t.ToneHz != 0 && !validTone(t.ToneHz) {
		return invalid("%.1f Hz is not a standard CTCSS tone", t.ToneHz)
	}
	switch {
	case t.ToneSource != "" && t.ToneSource != ToneFromSatnogs && t.ToneSource != ToneManual:
		return invalid("tone_source must be satnogs or manual")
	case t.ToneHz != 0 && t.ToneSource == "":
		t.ToneSource = ToneManual
	case t.ToneHz == 0 && t.ToneSource == ToneManual:
		t.ToneSource = "" // "no tone" by hand is simply no tone
	}
	if t.UplinkBand == "" {
		t.UplinkBand = "Sub"
	}
	if !validBand(t.UplinkBand) {
		return invalid("uplink_band must be Main or Sub")
	}
	return nil
}

// normalizeSimplex validates a half-duplex channel: one uplink and one
// downlink frequency on the same band.
func (t *Transponder) normalizeSimplex() error {
	if t.UplinkLowHz == 0 {
		t.UplinkLowHz = t.DownlinkLowHz
	}
	if t.UplinkHighHz == 0 {
		t.UplinkHighHz = t.UplinkLowHz
	}
	if t.DownlinkHighHz == 0 {
		t.DownlinkHighHz = t.DownlinkLowHz
	}
	if t.UplinkHighHz != t.UplinkLowHz || t.DownlinkHighHz != t.DownlinkLowHz {
		return invalid("a simplex channel has a single uplink and downlink frequency")
	}
	for _, hz := range []uint64{t.UplinkLowHz, t.DownlinkLowHz} {
		if !rig.InRxRange(hz) {
			return invalid("%d Hz is outside the IC-910 bands (144-148, 430-450, 1240-1300 MHz)", hz)
		}
	}
	if bandOf(t.UplinkLowHz) != bandOf(t.DownlinkLowHz) {
		return invalid("a simplex channel has uplink and downlink on the same band (use fm for two bands)")
	}
	if t.UplinkMode == "" {
		t.UplinkMode = "FM"
	}
	if t.DownlinkMode == "" {
		t.DownlinkMode = "FM"
	}
	t.UplinkMode, t.DownlinkMode = strings.ToUpper(t.UplinkMode), strings.ToUpper(t.DownlinkMode)
	if t.UplinkMode != "FM" || t.DownlinkMode != "FM" {
		return invalid("a simplex channel is FM (the duplex offset carries the uplink)")
	}
	if t.ToneHz != 0 && !validTone(t.ToneHz) {
		return invalid("%.1f Hz is not a standard CTCSS tone", t.ToneHz)
	}
	switch {
	case t.ToneSource != "" && t.ToneSource != ToneFromSatnogs && t.ToneSource != ToneManual:
		return invalid("tone_source must be satnogs or manual")
	case t.ToneHz != 0 && t.ToneSource == "":
		t.ToneSource = ToneManual
	case t.ToneHz == 0 && t.ToneSource == ToneManual:
		t.ToneSource = ""
	}
	if t.UplinkBand == "" {
		t.UplinkBand = "Sub"
	}
	if !validBand(t.UplinkBand) {
		return invalid("uplink_band must be Main or Sub")
	}
	return nil
}

// normalizeBeacon validates a receive-only channel: one downlink, no uplink,
// no tone.
func (t *Transponder) normalizeBeacon() error {
	if t.UplinkLowHz != 0 || t.UplinkHighHz != 0 {
		return invalid("a beacon is receive only: leave the uplink empty")
	}
	if t.DownlinkHighHz == 0 {
		t.DownlinkHighHz = t.DownlinkLowHz
	}
	if t.DownlinkHighHz != t.DownlinkLowHz {
		return invalid("a beacon has a single downlink frequency")
	}
	if !rig.InRxRange(t.DownlinkLowHz) {
		return invalid("%d Hz is outside the IC-910 bands (144-148, 430-450, 1240-1300 MHz)", t.DownlinkLowHz)
	}
	if t.DownlinkMode == "" {
		t.DownlinkMode = "CW"
	}
	t.DownlinkMode = strings.ToUpper(t.DownlinkMode)
	if !validMode(t.DownlinkMode) {
		return invalid("modes must be USB, LSB, CW or FM")
	}
	if t.ToneHz != 0 {
		return invalid("a beacon has no uplink, so no CTCSS tone")
	}
	t.UplinkMode, t.ToneSource = "", ""
	if t.UplinkBand == "" {
		t.UplinkBand = "Sub"
	}
	if !validBand(t.UplinkBand) {
		return invalid("uplink_band must be Main or Sub")
	}
	return nil
}

// Tune returns the uplink frequency paired with downlink hz on this
// transponder. hz is clamped to the passband; 0 selects its centre. For
// inverting transponders the uplink moves the opposite way.
func (t *Transponder) Tune(hz uint64) (uplink, downlink uint64) {
	if t.Single() {
		return t.UplinkLowHz, t.DownlinkLowHz
	}
	if hz == 0 {
		hz = (t.DownlinkLowHz + t.DownlinkHighHz) / 2
	}
	hz = min(max(hz, t.DownlinkLowHz), t.DownlinkHighHz)
	off := hz - t.DownlinkLowHz
	span := t.UplinkHighHz - t.UplinkLowHz
	off = min(off, span)
	if t.Type == TypeLinearInverting {
		return t.UplinkHighHz - off, hz
	}
	return t.UplinkLowHz + off, hz
}

// TuneUplink is the inverse of Tune for a linear transponder: the passband
// position (downlink, satellite frame) that pairs with uplink hz, clamped to
// the passband. The operator turned the uplink dial; the downlink follows.
func (t *Transponder) TuneUplink(hz uint64) (uplink, downlink uint64) {
	if t.Single() {
		return t.Tune(0)
	}
	hz = min(max(hz, t.UplinkLowHz), t.UplinkHighHz)
	off := hz - t.UplinkLowHz
	if t.Type == TypeLinearInverting {
		off = t.UplinkHighHz - hz
	}
	return t.Tune(t.DownlinkLowHz + off)
}

// DownlinkBand is the receiver that hears the downlink: Main unless the
// uplink is on Main. A simplex channel uses that receiver for both.
func (t *Transponder) DownlinkBand() string {
	if t.UplinkBand == "Main" {
		return "Sub"
	}
	return "Main"
}

// Normalize fills defaults and validates a repeater.
func (r *Repeater) Normalize() error {
	if !validName(r.Name) {
		return invalid("repeater name must be 1-64 characters of letters, digits, space, - _ . ( ) + , &")
	}
	if !rig.InRxRange(r.OutputHz) {
		return invalid("output_hz %d is outside the IC-910 bands", r.OutputHz)
	}
	if r.Shift == "" {
		r.Shift, r.OffsetHz = SuggestShift(r.OutputHz)
	}
	if r.Shift != "+" && r.Shift != "-" && r.Shift != "none" {
		return invalid(`shift must be "+", "-" or "none"`)
	}
	if r.OffsetHz < 0 || r.OffsetHz > 99_999_900 {
		return invalid("offset_hz out of range")
	}
	if r.Shift != "none" && r.OffsetHz == 0 {
		_, r.OffsetHz = SuggestShift(r.OutputHz)
	}
	switch r.ToneMode {
	case "":
		r.ToneMode = "none"
		if r.ToneHz != 0 {
			r.ToneMode = "tone"
		}
	case "none", "tone", "tsql":
	default:
		return invalid(`tone_mode must be "none", "tone" or "tsql"`)
	}
	if r.ToneMode != "none" && !validTone(r.ToneHz) {
		return invalid("tone_hz %.1f is not a standard CTCSS tone", r.ToneHz)
	}
	if !validBand(r.Band) {
		return invalid("band must be Main or Sub")
	}
	if r.Memory < 0 || r.Memory > rig.MemLast {
		return invalid("memory must be 1-99 (0 = none)")
	}
	return nil
}

// Normalize fills defaults and validates a simplex channel.
func (s *Simplex) Normalize() error {
	if !validName(s.Name) {
		return invalid("name must be 1-64 characters of letters, digits, space, - _ . ( ) + , &")
	}
	if !rig.InRxRange(s.FreqHz) {
		return invalid("freq_hz %d is outside the IC-910 bands", s.FreqHz)
	}
	if s.Mode == "" {
		s.Mode = "FM"
	}
	s.Mode = strings.ToUpper(s.Mode)
	if !validMode(s.Mode) {
		return invalid("mode must be USB, LSB, CW or FM")
	}
	if !validBand(s.Band) {
		return invalid("band must be Main or Sub")
	}
	if s.Memory < 0 || s.Memory > rig.MemLast {
		return invalid("memory must be 1-99 (0 = none)")
	}
	return nil
}

// SuggestShift proposes the repeater shift and offset for an output frequency
// from the common ITU Region 2 (North America) band plans. It is a starting
// point for quick entry; local plans differ.
func SuggestShift(out uint64) (shift string, offsetHz int) {
	mhz := float64(out) / 1e6
	switch {
	case mhz >= 144 && mhz < 148:
		switch {
		case mhz >= 145.1 && mhz < 145.5, mhz >= 146.6 && mhz < 147.0, mhz >= 147.6:
			return "-", 600_000
		case mhz >= 146.0 && mhz < 146.4, mhz >= 147.0 && mhz < 147.4:
			return "+", 600_000
		}
		return "none", 0
	case mhz >= 430 && mhz < 450:
		switch {
		case mhz >= 442 && mhz < 445:
			return "+", 5_000_000
		case mhz >= 447 && mhz < 450:
			return "-", 5_000_000
		}
		return "none", 0
	case mhz >= 1240 && mhz <= 1300:
		if mhz >= 1282 && mhz < 1288 {
			return "-", 12_000_000
		}
		return "none", 0
	}
	return "none", 0
}
