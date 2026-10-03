// Package tnc runs Direwolf as radio-ctl's soft TNC (ADR-0001): it renders
// direwolf.conf from a profile, supervises the child process, feeds it the
// hub's lossless audio over UDP, takes its TX audio back through a FIFO (or
// the ALSA loopback), keys the radio through the TX arbiter, and is the only
// client of its AGW port. On top of that it keeps the APRS station
// database, runs APRS messaging (retries, acks, dedup) and connected-mode
// AX.25 sessions, and publishes everything on the rig bus.
package tnc

import (
	"fmt"
	"slices"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/ax25"
)

// Channel is one Direwolf radio channel. Channel 0 is MAIN (left input,
// the only one that can transmit), channel 1 is SUB (right, receive-only).
type Channel struct {
	Enabled bool `json:"enabled"` // frames heard on a disabled channel are ignored
	Modem   int  `json:"modem"`   // baud: 300 or 1200 (AFSK); 9600 deferred (hardware doc §9)
}

// Profile is a TNC setup (plain data; stored with the settings).
type Profile struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Channels    [2]Channel `json:"channels"`
	// Path is the digipeater path for APRS packets radio-ctl sends.
	Path []string `json:"path"`
	// TXDelay and TXTail are in 10 ms units (Direwolf defaults 30 and 10).
	TXDelay  int `json:"txdelay"`
	TXTail   int `json:"txtail"`
	Persist  int `json:"persist"`
	SlotTime int `json:"slottime"`
	// FX25 adds FEC on transmit (0 off, 16/32/64 check bytes); IL2P instead
	// sends IL2P frames. Receivers decode both automatically.
	FX25 int  `json:"fx25,omitempty"`
	IL2P bool `json:"il2p,omitempty"`
	// Satellite marks profiles meant for a tracked pass (FM digipeater
	// satellites): the tracker owns the radio (satellite mode, Doppler).
	Satellite bool `json:"satellite,omitempty"`
	// Default frequencies (terrestrial profiles; the operator can change
	// them per profile). 0 = keep what the radio is on.
	Default Frequencies `json:"default"`
}

// Profiles are the built-in profiles. All are 1200 bps AFSK; a sat-9600
// profile waits for the 9600 wiring (hardware doc §9).
var Profiles = []Profile{
	{
		Name:        "aprs-1200",
		Description: "APRS: MAIN on the APRS frequency transmits and receives; SUB also decodes whatever it is tuned to (another band)",
		Channels:    [2]Channel{{Enabled: true, Modem: 1200}, {Enabled: true, Modem: 1200}},
		Path:        []string{"WIDE1-1", "WIDE2-1"},
		TXDelay:     30, TXTail: 10, Persist: 63, SlotTime: 10,
		Default: Frequencies{MainHz: 144_390_000}, // North America
	},
	{
		Name:        "packet-1200",
		Description: "AX.25 packet: BBS, nodes and keyboard-to-keyboard on MAIN (set the packet frequency)",
		Channels:    [2]Channel{{Enabled: true, Modem: 1200}, {Enabled: false, Modem: 1200}},
		Path:        nil,
		TXDelay:     30, TXTail: 10, Persist: 63, SlotTime: 10,
	},
	{
		Name:        "sat-1200",
		Description: "1200 bps FM digipeater satellites (ISS/ARISS 145.825): track the satellite on the Tracking page; the tracker tunes the radio and corrects Doppler",
		Channels:    [2]Channel{{Enabled: true, Modem: 1200}, {Enabled: false, Modem: 1200}},
		Path:        []string{"ARISS"},
		TXDelay:     40, TXTail: 10, Persist: 255, SlotTime: 0,
		Satellite: true,
	},
}

// ProfileByName returns a built-in profile.
func ProfileByName(name string) (Profile, bool) {
	i := slices.IndexFunc(Profiles, func(p Profile) bool { return p.Name == name })
	if i < 0 {
		return Profile{}, false
	}
	return Profiles[i], true
}

// Validate checks a profile.
func (p Profile) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("tnc: profile needs a name")
	}
	for i, c := range p.Channels {
		if c.Modem != 300 && c.Modem != 1200 {
			return fmt.Errorf("tnc: channel %d: modem must be 300 or 1200 (9600 is not wired)", i)
		}
	}
	if !p.Channels[0].Enabled {
		return fmt.Errorf("tnc: channel 0 (MAIN) must be enabled")
	}
	if len(p.Path) > 7 {
		return fmt.Errorf("tnc: path longer than 7 digipeaters")
	}
	for _, d := range p.Path {
		if _, err := ax25.ParseAddress(d); err != nil {
			return err
		}
	}
	for _, v := range []struct {
		name     string
		val, max int
	}{{"txdelay", p.TXDelay, 255}, {"txtail", p.TXTail, 255}, {"persist", p.Persist, 255}, {"slottime", p.SlotTime, 255}} {
		if v.val < 0 || v.val > v.max {
			return fmt.Errorf("tnc: %s out of range", v.name)
		}
	}
	switch p.FX25 {
	case 0, 16, 32, 64:
	default:
		return fmt.Errorf("tnc: fx25 must be 0, 16, 32 or 64")
	}
	return nil
}

// ConfParams are the runtime values the config needs.
type ConfParams struct {
	Callsign string // MYCALL
	UDPPort  int    // audio from the hub
	TXDevice string // Direwolf's output: "file:FILE=tx.fifo" (relative to its cwd) or plughw:Loopback,0,0
	AGWPort  int
	KISSPort int // 0 disables
}

// Render produces direwolf.conf. It never contains a PTT line: Direwolf
// has no way to key the radio. radio-ctl is the only TX authority (ADR-0001):
// it keys through the TX arbiter when Direwolf's TX audio arrives, plays it
// out and unkeys. (A Hamlib "PTT RIG 2 host:port" was tried and Direwolf 1.7
// with Hamlib 4.6 silently used localhost:4532 instead: whatever rigctld
// listens there would be keyed.)
func Render(p Profile, c ConfParams) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	call := strings.ToUpper(c.Callsign)
	if call == "" {
		call = "N0CALL" // Direwolf receives without a callsign; it refuses to transmit
	}
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("# Generated by radio-ctl for profile %q. Do not edit: it is rewritten at every start.", p.Name)
	w("ADEVICE UDP:%d %s", c.UDPPort, c.TXDevice)
	w("ARATE 48000")
	w("ACHANNELS 2")
	for i, ch := range p.Channels {
		w("")
		w("CHANNEL %d", i)
		w("MYCALL %s", call)
		w("MODEM %d", ch.Modem)
		if i == 0 {
			w("TXDELAY %d", p.TXDelay)
			w("TXTAIL %d", p.TXTail)
			w("PERSIST %d", p.Persist)
			w("SLOTTIME %d", p.SlotTime)
			switch {
			case p.IL2P:
				w("IL2PTX 1")
			case p.FX25 > 0:
				w("FX25TX %d", p.FX25)
			}
		}
	}
	w("")
	w("AGWPORT %d", c.AGWPort)
	w("KISSPORT %d", c.KISSPort)
	return b.String(), nil
}
