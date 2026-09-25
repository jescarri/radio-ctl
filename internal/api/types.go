package api

import (
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// This file defines the JSON wire types for the HTTP + WebSocket API (T5).
// All values are read through rig.Command so the API and the rigctld surface
// share one authoritative state engine.

type vfo struct {
	VFO string `json:"vfo"`
}

// freqReq is the body for POST /api/v1/freq.
type freqReq struct {
	Bank *string `json:"bank,omitempty"` // "MAIN"|"SUB"|"A"|"B"; default MAIN
	Hz   uint64  `json:"hz"`
}

// modeReq is the body for POST /api/v1/mode.
type modeReq struct {
	Bank     *string `json:"bank,omitempty"`
	Mode     string  `json:"mode"` // "LSB"|"USB"|"CW"|"FM"
	Passband *int    `json:"passband,omitempty"`
}

// pttReq is the body for POST /api/v1/ptt.
type pttReq struct {
	On bool `json:"on"`
}

// memReq is the body for POST /api/v1/mem.
type memReq struct {
	Mem int `json:"mem"`
}

// satelliteReq is the body for POST /api/v1/satellite (uplink/downlink pair, D2).
type satelliteReq struct {
	DownlinkHz *uint64 `json:"downlink_hz,omitempty"`
	DownMode   string  `json:"down_mode,omitempty"` // "LSB"|"USB"|"CW"|"FM"
	UplinkHz   *uint64 `json:"uplink_hz,omitempty"`
	UpMode     string  `json:"up_mode,omitempty"`
}

// bandscopeReq is the body for POST /api/v1/bandscope (D3).
type bandscopeReq struct {
	On        *bool `json:"on,omitempty"`
	SweepSec  *int  `json:"sweep_sec,omitempty"` // 3, 5, or 10
}

// meters is the live-meter snapshot (S/SWR/ALC/COMP, D7/D9), read via GetMeter.
type meters struct {
	SMeterSQL int `json:"s_meter_sql"`
	SWR       int `json:"swr"`
	ALC       int `json:"alc"`
	COMP      int `json:"comp"`
}

// satelliteState is the JSON shape for GET /api/v1/satellite (D2).
type satelliteState struct {
	SatMode    bool   `json:"sat_mode"`
	UplinkHz   uint64 `json:"uplink_hz"`
	UpMode     string `json:"up_mode"`
	DownlinkHz uint64 `json:"downlink_hz"`
	DownMode   string `json:"down_mode"`
}

// bandscopeState is the JSON shape for GET /api/v1/bandscope (D3). The IC-910
// has a simple spectrum panel, not a true waterfall — Note documents that.
type bandscopeState struct {
	On       bool   `json:"on"`
	SweepSec int    `json:"sweep_sec"`
	Note     string `json:"note"`
}

// splitState mirrors rig.Split in JSON.
type splitState struct {
	On    bool   `json:"on"`
	TxVFO string `json:"tx_vfo"`
}

// stateSnapshot is the full read model for GET /api/v1/state and the WS hello.
type stateSnapshot struct {
	VFO       string         `json:"vfo"`
	FreqHz    uint64         `json:"freq_hz"`
	Mode      string         `json:"mode"`
	Passband  int            `json:"passband"`
	Split     splitState     `json:"split"`
	RITHz     int            `json:"rit_hz"`
	XITHz     int            `json:"xit_hz"`
	PTT       bool           `json:"ptt"`
	DCD       bool           `json:"dcd"`
	Mem       int            `json:"mem"`
	Ant       int            `json:"ant"`
	DCS       int            `json:"dcs"` // DTCS code, 0 = none (D6).
	VoxDelay  int            `json:"vox_delay"`
	ModeQuirk bool           `json:"mode_quirk"` // D5 firmware FM/RTTY swap flag.
	Meters    meters         `json:"meters"`
	Bandscope bandscopeState `json:"bandscope"`
}

// wsMessage is the envelope for every WebSocket frame (both directions).
type wsMessage struct {
	Type string          `json:"type"` // "state" | "event" | "error"
	Data interface{}     `json:"data,omitempty"`
	Err  string          `json:"error,omitempty"`
}

// buildSnapshot reads the current state through cmd and assembles a snapshot.
// Individual read failures are tolerated (defaults kept) so one NAKing field
// does not blank the whole view.
func buildSnapshot(cmd rig.Command) stateSnapshot {
	s := stateSnapshot{VFO: "MAIN"}

	if v, err := cmd.GetVFO(); err == nil {
		s.VFO = v.String()
	}
	if hz, err := cmd.GetFreq(rig.VFOMain); err == nil {
		s.FreqHz = hz
	}
	if m, pb, err := cmd.GetMode(rig.VFOMain); err == nil {
		s.Mode = modeName(m)
		s.Passband = pb
	}
	if on, tx, err := cmd.GetSplitVFO(); err == nil {
		s.Split = splitState{On: on, TxVFO: tx.String()}
	}
	if v, err := cmd.GetRIT(); err == nil {
		s.RITHz = v
	}
	if v, err := cmd.GetXIT(); err == nil {
		s.XITHz = v
	}
	if on, err := cmd.GetPTT(); err == nil {
		s.PTT = on
	}
	if on, err := cmd.GetDCD(); err == nil {
		s.DCD = on
	}
	if n, err := cmd.GetMem(); err == nil {
		s.Mem = n
	}
	if n, err := cmd.GetAnt(); err == nil {
		s.Ant = n
	}
	// Meters (S/SWR/ALC/COMP) via GetMeter.
	if v, err := cmd.GetMeter(rig.MeterSQL); err == nil {
		s.Meters.SMeterSQL = v
	}
	if v, err := cmd.GetMeter(rig.MeterSWR); err == nil {
		s.Meters.SWR = v
	}
	if v, err := cmd.GetMeter(rig.MeterALC); err == nil {
		s.Meters.ALC = v
	}
	if v, err := cmd.GetMeter(rig.MeterCOMP); err == nil {
		s.Meters.COMP = v
	}
	if on, err := cmd.GetBandScope(); err == nil {
		s.Bandscope = bandscopeState{On: on}
	}
	if dcs, err := cmd.GetDCS(); err == nil {
		s.DCS = dcs
	}
	if vd, err := cmd.GetVoxDelay(); err == nil {
		s.VoxDelay = vd
	}
	if qk, err := cmd.GetModeMapQuirk(); err == nil {
		s.ModeQuirk = qk
	}
	return s
}

// modeName maps a civ.Mode to its rigctl token (LSB/USB/CW/FM).
func modeName(m civ.Mode) string {
	switch m {
	case civ.ModeLSB:
		return "LSB"
	case civ.ModeUSB:
		return "USB"
	case civ.ModeCW:
		return "CW"
	case civ.ModeFM:
		return "FM"
	default:
		return "UNKNOWN"
	}
}
