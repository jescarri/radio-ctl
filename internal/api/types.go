package api

import (
	"net/http"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// JSON request bodies. Pointer fields are optional.

type vfoReq struct {
	VFO string `json:"vfo"`
}

type freqReq struct {
	VFO string `json:"vfo,omitempty"`
	Hz  uint64 `json:"hz"`
}

type modeReq struct {
	VFO     string `json:"vfo,omitempty"`
	Mode    string `json:"mode"`
	WidthHz *int   `json:"width_hz,omitempty"` // omitted = normal passband, -1 = keep
}

type levelReq struct {
	VFO   string  `json:"vfo,omitempty"`
	Value float64 `json:"value"`
}

type funcReq struct {
	VFO string `json:"vfo,omitempty"`
	On  bool   `json:"on"`
}

type splitReq struct {
	On     bool    `json:"on"`
	TxVFO  string  `json:"tx_vfo,omitempty"`
	TxHz   *uint64 `json:"tx_hz,omitempty"`
	TxMode string  `json:"tx_mode,omitempty"`
}

type repeaterReq struct {
	VFO      string   `json:"vfo,omitempty"`
	Shift    *string  `json:"shift,omitempty"` // "+", "-", "none"
	OffsetHz *int     `json:"offset_hz,omitempty"`
	ToneHz   *float64 `json:"tone_hz,omitempty"`
	ToneMode *string  `json:"tone_mode,omitempty"` // "none", "tone", "tsql"
	TSQLHz   *float64 `json:"tsql_hz,omitempty"`
}

type tsReq struct {
	Hz int `json:"hz"`
}

type agcReq struct {
	Value string `json:"value"` // OFF, FAST, SLOW, …
}

type ritReq struct {
	Select string `json:"select"` // off, on, subdial
}

type memSelectReq struct {
	Channel int `json:"channel"`
}

type opReq struct {
	VFO string `json:"vfo,omitempty"`
	Op  string `json:"op"`
}

type pttReq struct {
	On bool `json:"on"`
}

type civReq struct {
	Frame string `json:"frame"` // hex bytes, e.g. "FE FE 60 E0 03 FD"
}

// errorBody is every error response.
type errorBody struct {
	Error  string `json:"error"`
	Code   string `json:"code"`   // Hamlib error name, e.g. "ERJCTED"
	Hamlib int    `json:"hamlib"` // Hamlib return code, e.g. -9
}

// httpStatus maps a Hamlib error code to an HTTP status.
func httpStatus(c rig.Code) int {
	switch c {
	case rig.OK:
		return http.StatusOK
	case rig.EINVAL, rig.EARG, rig.EDOM, rig.EVFO, rig.ETRUNC:
		return http.StatusBadRequest
	case rig.ENAVAIL, rig.ENIMPL, rig.EDEPRECATED, rig.ENTARGET:
		return http.StatusNotImplemented
	case rig.ERJCTED:
		return http.StatusConflict
	case rig.ETIMEOUT:
		return http.StatusGatewayTimeout
	case rig.ESECURITY, rig.EACCESS:
		return http.StatusForbidden
	case rig.EPOWER:
		return http.StatusServiceUnavailable
	}
	return http.StatusBadGateway
}
