package store

import (
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
)

// seedDocument is the starting data for a new database: common amateur
// satellites (check current frequencies with AMSAT before a pass), the
// repeater the radio was tuned to during commissioning, and the 2 m calling
// frequency.
var seedDocument = Document{
	Version: ExportVersion,
	Satellites: []Satellite{
		{Name: "ISS", NoradID: 25544, Source: SourceSatnogs, Notes: "Cross-band FM repeater; check ARISS for the current mode",
			Transponders: []Transponder{{Name: "FM repeater", Type: TypeFM,
				UplinkLowHz: 145_990_000, DownlinkLowHz: 437_800_000, ToneHz: 67.0}}},
		{Name: "SO-50", NoradID: 27607, Source: SourceSatnogs,
			Transponders: []Transponder{{Name: "FM", Type: TypeFM,
				UplinkLowHz: 145_850_000, DownlinkLowHz: 436_795_000, ToneHz: 67.0}}},
		{Name: "RS-44", NoradID: 44909, Source: SourceSatnogs,
			Transponders: []Transponder{{Name: "Linear", Type: TypeLinearInverting,
				UplinkLowHz: 145_935_000, UplinkHighHz: 145_995_000, UplinkMode: "LSB",
				DownlinkLowHz: 435_610_000, DownlinkHighHz: 435_670_000, DownlinkMode: "USB"}}},
		{Name: "AO-7", NoradID: 7530, Source: SourceSatnogs, Notes: "Mode B (70 cm up, 2 m down) when in sunlight",
			Transponders: []Transponder{{Name: "Mode B", Type: TypeLinearInverting,
				UplinkLowHz: 432_125_000, UplinkHighHz: 432_175_000, UplinkMode: "LSB",
				DownlinkLowHz: 145_925_000, DownlinkHighHz: 145_975_000, DownlinkMode: "USB"}}},
	},
	Repeaters: []Repeater{
		{Name: "local-146.940", OutputHz: 146_940_000, Shift: "-", OffsetHz: 600_000, ToneMode: "tone", ToneHz: 88.5,
			Notes: "The repeater the radio was on at commissioning"},
	},
	Simplex: []Simplex{
		{Name: "2m-calling", FreqHz: 146_520_000, Mode: "FM"},
		{Name: "70cm-calling", FreqHz: 446_000_000, Mode: "FM"},
	},
}

// Seed loads the starting data into an empty database.
// The starter satellites are SatNOGS-sourced: the first catalog sync fills in
// all their channels (beacons, APRS, telemetry) and keeps them current.

// IsUnchangedSeed reports whether sat is still exactly a starter satellite as
// first created (so it can safely be handed to SatNOGS syncs). Databases
// created before the starter entries were SatNOGS-sourced hold them as
// "manual".
func IsUnchangedSeed(sat Satellite) bool {
	for _, seed := range seedDocument.Satellites {
		if seed.NoradID != sat.NoradID || seed.Name != sat.Name || len(seed.Transponders) != len(sat.Transponders) {
			continue
		}
		same := true
		for i, a := range seed.Transponders {
			_ = a.Normalize()
			b := sat.Transponders[i]
			if a.Name != b.Name || a.Type != b.Type || a.UplinkLowHz != b.UplinkLowHz || a.UplinkHighHz != b.UplinkHighHz ||
				a.DownlinkLowHz != b.DownlinkLowHz || a.DownlinkHighHz != b.DownlinkHighHz || a.UplinkMode != b.UplinkMode ||
				a.DownlinkMode != b.DownlinkMode || a.ToneHz != b.ToneHz || a.UplinkBand != b.UplinkBand {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

func (s *Store) Seed() error {
	doc := seedDocument
	for i := range doc.Satellites {
		if err := doc.Satellites[i].Normalize(); err != nil {
			return fmt.Errorf("seed %s: %w", doc.Satellites[i].Name, err)
		}
	}
	return s.importDocument(doc)
}

// ImportPresets migrates a legacy presets.json into the store: repeater and
// simplex presets become entries; each satellite preset becomes a satellite
// with one transponder.
func (s *Store) ImportPresets(list []preset.Preset) error {
	doc := Document{Version: ExportVersion}
	for _, p := range list {
		switch p.Kind {
		case preset.KindRepeater:
			r := p.Repeater
			doc.Repeaters = append(doc.Repeaters, Repeater{Name: p.Name, OutputHz: r.OutputHz, Shift: r.Shift,
				OffsetHz: r.OffsetHz, ToneMode: r.ToneMode, ToneHz: r.ToneHz, Band: r.Band, Narrow: r.Narrow,
				Memory: r.Memory, Notes: p.Description})
		case preset.KindSimplex:
			x := p.Simplex
			doc.Simplex = append(doc.Simplex, Simplex{Name: p.Name, FreqHz: x.FreqHz, Mode: x.Mode, Band: x.Band,
				Memory: x.Memory, Notes: p.Description})
		case preset.KindSatellite:
			doc.Satellites = append(doc.Satellites, satelliteFromPreset(p))
		}
	}
	return s.importDocument(doc)
}

func satelliteFromPreset(p preset.Preset) Satellite {
	c := p.Satellite
	typ := TypeFM
	if c.UplinkMode != "FM" || c.DownlinkMode != "FM" {
		typ = TypeLinear
		if c.Inverting {
			typ = TypeLinearInverting
		}
	}
	t := Transponder{Name: "Default", Type: typ, UplinkLowHz: c.UplinkHz, DownlinkLowHz: c.DownlinkHz,
		UplinkMode: c.UplinkMode, DownlinkMode: c.DownlinkMode, ToneHz: c.UplinkToneHz, UplinkBand: c.UplinkBand}
	if typ != TypeFM {
		// A preset carries one centre frequency; give it a 1 kHz passband.
		t.UplinkLowHz, t.UplinkHighHz = c.UplinkHz-500, c.UplinkHz+500
		t.DownlinkLowHz, t.DownlinkHighHz = c.DownlinkHz-500, c.DownlinkHz+500
	}
	return Satellite{Name: p.Name, Notes: p.Description, Transponders: []Transponder{t}}
}

func (s *Store) importDocument(doc Document) error {
	b, err := yamlMarshal(doc)
	if err != nil {
		return err
	}
	_, err = s.Import(b, ImportMerge)
	return err
}
