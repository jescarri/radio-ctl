// Package api is radio-ctl's modern control plane: a JSON REST API and a
// WebSocket that streams live radio events and accepts the same REST calls as
// RPC messages. It drives the same *rig.Rig as the rigctld surface, so both
// always see one consistent radio state.
//
// VFO names follow Hamlib spelling (VFOA, VFOB, Main, Sub, MainA, …, MEM,
// currVFO; A/B/MAIN/SUB are accepted too). Unlike rigctld, Main and Sub always
// address the IC-910's two receivers (bands), in or out of satellite mode.
package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rtc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/satdb"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tnc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tracker"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// Options describe the daemon for /api/v1/info.
type Options struct {
	Version  string
	Device   string // serial device, or "fake-rig"
	Baud     int
	ReadOnly bool
	// UI, when set, is served at "/" (the embedded web console).
	UI http.Handler
	// Sats is the satellite catalog / orbital element service; nil gets an
	// offline one over the store.
	Sats *satdb.Service
	// Tracker is the Doppler tracker; nil gets one (simulating when
	// ReadOnly) whose loop is not running — only explicit calls update it.
	Tracker *tracker.Tracker
	// Audio is the audio hub (ADR-0002); nil disables the audio endpoints.
	Audio *audio.Hub
	// RTC serves browser audio sessions; nil disables them.
	RTC *rtc.Server
	// TX is the TX arbiter; nil means no transmit audio path.
	TX *txarb.Arbiter
	// TNC is the Direwolf soft TNC (ADR-0001); nil without audio.
	TNC *tnc.Service
	// EnforceOrigin refuses cross-origin state-changing requests and
	// WebSocket upgrades (on whenever transmit is enabled: CSRF guard).
	EnforceOrigin bool
	// AllowedOrigins are extra origins accepted by the check.
	AllowedOrigins []string
	// TrustForwarded compares the Origin with X-Forwarded-Host (behind a
	// reverse proxy that rewrites Host).
	TrustForwarded bool
}

// Server is the HTTP + WebSocket surface.
type Server struct {
	rig     *rig.Rig
	store   *store.Store
	sats    *satdb.Service
	tracker *tracker.Tracker
	passes  *passCache
	presets preset.Source
	opts    Options
	log     *slog.Logger
	mux     *http.ServeMux
	hub     *hub
}

// New builds the API over r and the data store st. A nil st gets a private
// in-memory store with the seed data (tests, throwaway runs).
func New(r *rig.Rig, st *store.Store, opts Options, log *slog.Logger) *Server {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if st == nil {
		var err error
		if st, _, err = store.Open(":memory:"); err != nil {
			panic(err)
		}
		if err := st.Seed(); err != nil {
			panic(err)
		}
	}
	s := &Server{rig: r, store: st, presets: st.Presets(), opts: opts, log: log, mux: http.NewServeMux(),
		sats: opts.Sats, tracker: opts.Tracker, passes: newPassCache()}
	if s.sats == nil {
		var err error
		if s.sats, err = satdb.New(st, satdb.Config{Offline: true}, log); err != nil {
			panic(err)
		}
	}
	if s.tracker == nil {
		s.tracker = tracker.New(tracker.Options{Rig: r, Store: st, Orbits: s.sats, Simulate: opts.ReadOnly, Log: log})
	}
	s.hub = newHub(s, log)
	r.Bus().Subscribe(s.hub.publish)
	s.sats.OnChange(func(what string) { s.changed(what, "synced", 0) })
	s.tracker.SetOnUpdate(func(st tracker.Status) { s.hub.broadcast("tracking", st) })
	if opts.Audio != nil {
		opts.Audio.SetOnStatus(func(st audio.Status) {
			if s.hub.clientCount() > 0 {
				s.hub.broadcast("audio", st)
			}
		})
	}
	s.routes()
	return s
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler { return s.guard(s.mux) }

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("GET /api/v1/info", s.getInfo)
	m.HandleFunc("GET /api/v1/caps", s.getCaps)
	m.HandleFunc("GET /api/v1/state", s.getState)
	m.HandleFunc("GET /api/v1/vfo", s.getVFO)
	m.HandleFunc("PUT /api/v1/vfo", s.putVFO)
	m.HandleFunc("GET /api/v1/freq", s.getFreq)
	m.HandleFunc("PUT /api/v1/freq", s.putFreq)
	m.HandleFunc("GET /api/v1/mode", s.getMode)
	m.HandleFunc("PUT /api/v1/mode", s.putMode)
	m.HandleFunc("GET /api/v1/levels", s.getLevels)
	m.HandleFunc("GET /api/v1/levels/{name}", s.getLevel)
	m.HandleFunc("PUT /api/v1/levels/{name}", s.putLevel)
	m.HandleFunc("GET /api/v1/funcs", s.getFuncs)
	m.HandleFunc("GET /api/v1/funcs/{name}", s.getFunc)
	m.HandleFunc("PUT /api/v1/funcs/{name}", s.putFunc)
	m.HandleFunc("GET /api/v1/meters", s.getMeters)
	m.HandleFunc("GET /api/v1/split", s.getSplit)
	m.HandleFunc("PUT /api/v1/split", s.putSplit)
	m.HandleFunc("GET /api/v1/repeater", s.getRepeater)
	m.HandleFunc("PUT /api/v1/repeater", s.putRepeater)
	m.HandleFunc("GET /api/v1/tuning-step", s.getTS)
	m.HandleFunc("PUT /api/v1/tuning-step", s.putTS)
	m.HandleFunc("GET /api/v1/agc", s.getAGC)
	m.HandleFunc("PUT /api/v1/agc", s.putAGC)
	m.HandleFunc("GET /api/v1/rit", s.getRIT)
	m.HandleFunc("PUT /api/v1/rit", s.putRIT)
	m.HandleFunc("GET /api/v1/ptt", s.getPTT)
	m.HandleFunc("PUT /api/v1/ptt", s.putPTT)
	m.HandleFunc("PUT /api/v1/memory/select", s.putMemSelect)
	m.HandleFunc("PUT /api/v1/memory/{ch}", s.putMemory)
	m.HandleFunc("POST /api/v1/memory/{ch}/recall", s.recallMemory)
	m.HandleFunc("DELETE /api/v1/memory/{ch}", s.deleteMemory)
	m.HandleFunc("POST /api/v1/vfo-op", s.postVFOOp)
	m.HandleFunc("POST /api/v1/scan", s.postScan)
	m.HandleFunc("GET /api/v1/satellite", s.getSatellite)
	m.HandleFunc("PUT /api/v1/satellite", s.putSatellite)
	m.HandleFunc("GET /api/v1/presets", s.listPresets)
	m.HandleFunc("GET /api/v1/presets/{name}", s.getPreset)
	m.HandleFunc("PUT /api/v1/presets/{name}", s.putPreset)
	m.HandleFunc("DELETE /api/v1/presets/{name}", s.deletePreset)
	m.HandleFunc("POST /api/v1/presets/{name}/apply", s.applyPreset)
	m.HandleFunc("POST /api/v1/civ", s.postCIV)
	s.catalogRoutes()
	s.satRoutes()
	s.audioRoutes()
	s.tncRoutes()
	m.HandleFunc("GET /ws", s.hub.serveWS)
	if s.opts.UI != nil {
		m.Handle("GET /", s.opts.UI)
	}
}

// --- helpers ------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := rig.CodeOf(err)
	writeJSON(w, httpStatus(code), errorBody{Error: err.Error(), Code: code.String(), Hamlib: -int(code)})
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, errorBody{Error: msg, Code: rig.EINVAL.String(), Hamlib: -int(rig.EINVAL)})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		badRequest(w, "reading body: "+err.Error())
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// parseVFO resolves an API VFO name; empty means the current VFO.
func parseVFO(s string) (rig.VFO, bool) {
	if s == "" || strings.EqualFold(s, "current") {
		return rig.VFOCurr, true
	}
	v := rig.ParseVFO(s)
	return v, v != rig.VFONone
}

func vfoParam(w http.ResponseWriter, s string) (rig.VFO, bool) {
	v, ok := parseVFO(s)
	if !ok {
		badRequest(w, "unknown vfo "+strconv.Quote(s)+" (use VFOA, VFOB, Main, Sub, MainA, MainB, SubA, SubB, MEM or current)")
	}
	return v, ok
}

// run executes fn under the rig operation lock and writes its result.
func (s *Server) run(w http.ResponseWriter, fn func(sess *rig.Session) (any, error)) {
	var out any
	err := s.rig.Do(func(sess *rig.Session) error {
		var err error
		out, err = fn(sess)
		return err
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// --- info / caps / state ----------------------------------------------------------

func (s *Server) getInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{
		"model":            "IC-910",
		"hamlib_model":     rig.Model,
		"version":          s.opts.Version,
		"device":           s.opts.Device,
		"baud":             s.opts.Baud,
		"read_only":        s.opts.ReadOnly,
		"transmit_enabled": s.rig.TransmitAllowed(),
	})
}

func (s *Server) getCaps(w http.ResponseWriter, _ *http.Request) {
	levels := []map[string]any{}
	for _, l := range rig.Levels() {
		levels = append(levels, map[string]any{"name": l.Name, "float": l.Float, "get": l.Get, "set": l.Set})
	}
	funcs := []map[string]any{}
	for _, f := range rig.Funcs() {
		funcs = append(funcs, map[string]any{"name": f.Name, "get": f.Get, "set": true})
	}
	tones := make([]float64, 0, len(rig.CTCSSTones))
	for _, t := range rig.CTCSSTones {
		tones = append(tones, float64(t)/10)
	}
	steps := []int{}
	for _, ts := range civ.TuningStepsIC910 {
		steps = append(steps, ts.Hz)
	}
	bands := []map[string]any{}
	for i, r := range rig.RxRanges {
		bands = append(bands, map[string]any{"start_hz": r.Start, "end_hz": r.End, "tx_max_mw": rig.TxRanges[i].HighMW})
	}
	writeJSON(w, 200, map[string]any{
		"modes":        []string{"LSB", "USB", "CW", "FM"},
		"vfos":         []string{"VFOA", "VFOB", "Main", "Sub", "MainA", "MainB", "SubA", "SubB", "MEM"},
		"levels":       levels,
		"funcs":        funcs,
		"ctcss_tones":  tones,
		"tuning_steps": steps,
		"bands":        bands,
		"memory":       map[string]int{"first": rig.MemFirst, "last": rig.MemLast, "edge_first": rig.EdgeFirst, "edge_last": rig.EdgeLast, "call": rig.CallChan},
		"agc":          agcNames(),
		"vfo_ops":      []string{"CPY", "XCHG", "FROM_VFO", "TO_VFO", "MCL"},
		"scan_ops":     []string{"MEM", "STOP"},
		"not_available_on_ic910": []string{
			"RIT/XIT offset over CAT (only the RIT switch, /api/v1/rit)", "antenna select", "DCS",
			"SWR/ALC/COMP/power meters", "reading split or tuning step back from the radio",
		},
	})
}

func agcNames() []string {
	out := []string{}
	for _, k := range []int{civ.D_AGC_OFF, civ.D_AGC_SUPERFAST, civ.D_AGC_FAST, civ.D_AGC_SLOW, civ.D_AGC_USER, civ.D_AGC_MID, civ.D_AGC_AUTO} {
		out = append(out, rig.AGCNames[k])
	}
	return out
}

// getState returns the cached state; ?refresh=true re-reads the selected
// receiver first, ?refresh=all both receivers.
func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	if q := r.URL.Query().Get("refresh"); q == "true" || q == "all" {
		var refreshErr error
		_ = s.rig.Do(func(sess *rig.Session) error {
			if q == "all" {
				refreshErr = sess.RefreshAll()
			} else {
				refreshErr = sess.Refresh()
			}
			return nil
		})
		if refreshErr != nil && rig.CodeOf(refreshErr) == rig.ETIMEOUT {
			writeErr(w, refreshErr)
			return
		}
	}
	writeJSON(w, 200, s.rig.Snapshot())
}

// --- VFO / freq / mode -------------------------------------------------------------

func (s *Server) getVFO(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]string{"vfo": s.rig.CurrentVFO().String()})
}

func (s *Server) putVFO(w http.ResponseWriter, r *http.Request) {
	var req vfoReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]string{"vfo": v.String()}, sess.SetVFO(v)
	})
}

func (s *Server) getFreq(w http.ResponseWriter, r *http.Request) {
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		hz, err := sess.GetFreq(v)
		return map[string]any{"vfo": vfoName(s, v), "hz": hz}, err
	})
}

func vfoName(s *Server, v rig.VFO) string {
	if v == rig.VFOCurr {
		return s.rig.CurrentVFO().String()
	}
	return v.String()
}

func (s *Server) putFreq(w http.ResponseWriter, r *http.Request) {
	var req freqReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	if !rig.InRxRange(req.Hz) {
		badRequest(w, "hz is outside the IC-910 bands (144-148, 430-450, 1240-1300 MHz)")
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]any{"vfo": vfoName(s, v), "hz": req.Hz}, sess.SetFreq(v, req.Hz)
	})
}

func (s *Server) getMode(w http.ResponseWriter, r *http.Request) {
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		m, wd, err := sess.GetMode(v)
		return map[string]any{"vfo": vfoName(s, v), "mode": rig.ModeName(m), "width_hz": wd}, err
	})
}

func (s *Server) putMode(w http.ResponseWriter, r *http.Request) {
	var req modeReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	m, okm := rig.ParseMode(strings.ToUpper(req.Mode))
	if !okm {
		badRequest(w, "mode must be LSB, USB, CW or FM")
		return
	}
	width := rig.PassbandNormal
	if req.WidthHz != nil {
		width = *req.WidthHz
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		if err := sess.SetMode(v, m, width); err != nil {
			return nil, err
		}
		m2, w2, err := sess.GetMode(v)
		return map[string]any{"vfo": vfoName(s, v), "mode": rig.ModeName(m2), "width_hz": w2}, err
	})
}

// --- levels / funcs / meters -----------------------------------------------------

func levelJSON(name string, v rig.Value) any {
	for _, l := range rig.Levels() {
		if l.Name == name && l.Float {
			return map[string]any{"name": name, "value": math.Round(float64(v.F)*1e6) / 1e6}
		}
	}
	return map[string]any{"name": name, "value": v.I}
}

func (s *Server) getLevels(w http.ResponseWriter, r *http.Request) {
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		out := map[string]any{}
		for _, l := range rig.Levels() {
			if !l.Get || l.Name == "RAWSTR" {
				continue
			}
			val, err := sess.GetLevel(v, l.Name)
			if err != nil {
				out[l.Name] = map[string]string{"error": rig.CodeOf(err).String()}
				continue
			}
			out[l.Name] = levelJSON(l.Name, val).(map[string]any)["value"]
		}
		return out, nil
	})
}

func (s *Server) getLevel(w http.ResponseWriter, r *http.Request) {
	name := strings.ToUpper(r.PathValue("name"))
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		val, err := sess.GetLevel(v, name)
		return levelJSON(name, val), err
	})
}

func (s *Server) putLevel(w http.ResponseWriter, r *http.Request) {
	name := strings.ToUpper(r.PathValue("name"))
	var req levelReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	var val rig.Value
	isFloat := false
	for _, l := range rig.Levels() {
		if l.Name == name {
			isFloat = l.Float
		}
	}
	if isFloat {
		if req.Value < 0 || req.Value > 1 {
			badRequest(w, name+" is a 0.0-1.0 level")
			return
		}
		val.F = float32(req.Value)
	} else {
		val.I = int(math.Round(req.Value))
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		if err := sess.SetLevel(v, name, val); err != nil {
			return nil, err
		}
		got, err := sess.GetLevel(v, name)
		return levelJSON(name, got), err
	})
}

func (s *Server) getFuncs(w http.ResponseWriter, r *http.Request) {
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		out := map[string]any{}
		for _, f := range rig.Funcs() {
			if !f.Get {
				continue
			}
			on, err := sess.GetFunc(v, f.Name)
			if err != nil {
				out[f.Name] = map[string]string{"error": rig.CodeOf(err).String()}
				continue
			}
			out[f.Name] = on
		}
		return out, nil
	})
}

func (s *Server) getFunc(w http.ResponseWriter, r *http.Request) {
	name := strings.ToUpper(r.PathValue("name"))
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		on, err := sess.GetFunc(v, name)
		return map[string]any{"name": name, "on": on}, err
	})
}

func (s *Server) putFunc(w http.ResponseWriter, r *http.Request) {
	name := strings.ToUpper(r.PathValue("name"))
	var req funcReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]any{"name": name, "on": req.On}, sess.SetFunc(v, name, req.On)
	})
}

func (s *Server) getMeters(w http.ResponseWriter, _ *http.Request) {
	s.run(w, func(sess *rig.Session) (any, error) {
		raw, err := sess.GetLevel(rig.VFOCurr, "RAWSTR")
		if err != nil {
			return nil, err
		}
		db, _ := sess.GetLevel(rig.VFOCurr, "STRENGTH")
		open, err := sess.GetDCD()
		return map[string]any{
			"strength_db": db.I, "raw": raw.I, "s_units": sUnits(db.I), "squelch_open": open,
			"note": "the IC-910 reports only the S-meter and squelch over CAT (no SWR/ALC/COMP/power readback)",
		}, err
	})
}

// sUnits renders a Hamlib STRENGTH value (dB relative to S9) as S-units.
func sUnits(db int) string {
	if db >= 0 {
		if db == 0 {
			return "S9"
		}
		return "S9+" + strconv.Itoa(db)
	}
	s := 9 + int(math.Floor(float64(db)/6+0.5))
	if s < 0 {
		s = 0
	}
	return "S" + strconv.Itoa(s)
}

// --- split / repeater / tuning / agc / rit / ptt ----------------------------------

func (s *Server) getSplit(w http.ResponseWriter, _ *http.Request) {
	split, tx := s.rig.GetSplitVFO()
	writeJSON(w, 200, map[string]any{"on": split == rig.SplitOn, "tx_vfo": tx.String(), "sat_mode": s.rig.Snapshot().SatMode,
		"note": "the IC-910 cannot report split; this is the state set through radio-ctl"})
}

func (s *Server) putSplit(w http.ResponseWriter, r *http.Request) {
	var req splitReq
	if !decode(w, r, &req) {
		return
	}
	tx := rig.VFOB
	if req.TxVFO != "" {
		var ok bool
		if tx, ok = vfoParam(w, req.TxVFO); !ok {
			return
		}
	}
	var txMode rig.Mode = rig.ModeNone
	if req.TxMode != "" {
		m, ok := rig.ParseMode(strings.ToUpper(req.TxMode))
		if !ok {
			badRequest(w, "tx_mode must be LSB, USB, CW or FM")
			return
		}
		txMode = m
	}
	split := rig.SplitOff
	if req.On {
		split = rig.SplitOn
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		if err := sess.SetSplitVFO(rig.VFOCurr, split, tx); err != nil {
			return nil, err
		}
		if req.TxHz != nil {
			if err := sess.SetSplitFreq(*req.TxHz); err != nil {
				return nil, err
			}
		}
		if txMode != rig.ModeNone {
			if err := sess.SetSplitMode(txMode, rig.PassbandNormal); err != nil {
				return nil, err
			}
		}
		sp, t := s.rig.GetSplitVFO()
		return map[string]any{"on": sp == rig.SplitOn, "tx_vfo": t.String(), "sat_mode": s.rig.Snapshot().SatMode}, nil
	})
}

func (s *Server) getRepeater(w http.ResponseWriter, r *http.Request) {
	v, ok := vfoParam(w, r.URL.Query().Get("vfo"))
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		out := map[string]any{"vfo": vfoName(s, v)}
		offs, err := sess.GetRptrOffs(v)
		if err != nil {
			return nil, err
		}
		out["offset_hz"] = offs
		if sh, known := s.rig.RptrShift(v); known {
			out["shift"] = sh.String()
		} else {
			out["shift"] = nil
			out["shift_note"] = "the IC-910 cannot report duplex direction; set it once through radio-ctl"
		}
		if t, err := sess.GetCTCSSTone(v); err == nil {
			out["tone_hz"] = float64(t) / 10
		}
		if t, err := sess.GetCTCSSSql(v); err == nil {
			out["tsql_hz"] = float64(t) / 10
		}
		tone, err1 := sess.GetFunc(v, "TONE")
		tsql, err2 := sess.GetFunc(v, "TSQL")
		if err1 == nil && err2 == nil {
			switch {
			case tsql:
				out["tone_mode"] = "tsql"
			case tone:
				out["tone_mode"] = "tone"
			default:
				out["tone_mode"] = "none"
			}
		}
		return out, nil
	})
}

func toneTenths(hz float64) (int, error) {
	t := int(math.Round(hz * 10))
	for _, v := range rig.CTCSSTones {
		if v == t {
			return t, nil
		}
	}
	return 0, errors.New(strconv.FormatFloat(hz, 'f', 1, 64) + " Hz is not a standard CTCSS tone")
}

func (s *Server) putRepeater(w http.ResponseWriter, r *http.Request) {
	var req repeaterReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	var tone, tsql int
	var err error
	if req.ToneHz != nil {
		if tone, err = toneTenths(*req.ToneHz); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	if req.TSQLHz != nil {
		if tsql, err = toneTenths(*req.TSQLHz); err != nil {
			badRequest(w, err.Error())
			return
		}
	}
	if req.ToneMode != nil && *req.ToneMode != "none" && *req.ToneMode != "tone" && *req.ToneMode != "tsql" {
		badRequest(w, `tone_mode must be "none", "tone" or "tsql"`)
		return
	}
	if req.Shift != nil && *req.Shift != "+" && *req.Shift != "-" && *req.Shift != "none" {
		badRequest(w, `shift must be "+", "-" or "none"`)
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		if req.Shift != nil {
			if err := sess.SetRptrShift(v, rig.ParseShift(*req.Shift)); err != nil {
				return nil, err
			}
		}
		if req.OffsetHz != nil {
			if err := sess.SetRptrOffs(v, *req.OffsetHz); err != nil {
				return nil, err
			}
		}
		if req.ToneHz != nil {
			if err := sess.SetCTCSSTone(v, tone); err != nil {
				return nil, err
			}
		}
		if req.TSQLHz != nil {
			if err := sess.SetCTCSSSql(v, tsql); err != nil {
				return nil, err
			}
		}
		if req.ToneMode != nil {
			if err := sess.SetFunc(v, "TONE", *req.ToneMode == "tone" || *req.ToneMode == "tsql"); err != nil {
				return nil, err
			}
			if err := sess.SetFunc(v, "TSQL", *req.ToneMode == "tsql"); err != nil {
				return nil, err
			}
		}
		return map[string]string{"status": "ok"}, nil
	})
}

func (s *Server) getTS(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"hz": s.rig.TuningStep(),
		"note": "the IC-910 cannot report its tuning step; this is the value set through radio-ctl (0 = unknown)"})
}

func (s *Server) putTS(w http.ResponseWriter, r *http.Request) {
	var req tsReq
	if !decode(w, r, &req) {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) { return map[string]int{"hz": req.Hz}, sess.SetTS(req.Hz) })
}

func (s *Server) getAGC(w http.ResponseWriter, _ *http.Request) {
	s.run(w, func(sess *rig.Session) (any, error) {
		v, err := sess.GetAGC()
		return map[string]any{"value": rig.AGCNames[v], "raw": v}, err
	})
}

func (s *Server) putAGC(w http.ResponseWriter, r *http.Request) {
	var req agcReq
	if !decode(w, r, &req) {
		return
	}
	for k, n := range rig.AGCNames {
		if strings.EqualFold(n, req.Value) {
			s.run(w, func(sess *rig.Session) (any, error) { return map[string]string{"value": n}, sess.SetAGC(k) })
			return
		}
	}
	badRequest(w, "value must be one of "+strings.Join(agcNames(), ", "))
}

var ritNames = []string{"off", "on", "subdial"}

func (s *Server) getRIT(w http.ResponseWriter, _ *http.Request) {
	s.run(w, func(sess *rig.Session) (any, error) {
		v, err := sess.GetRITSelect()
		if err != nil {
			return nil, err
		}
		return map[string]any{"select": ritNames[min(v, 2)], "note": "the IC-910 RIT offset knob is not reachable over CAT"}, nil
	})
}

func (s *Server) putRIT(w http.ResponseWriter, r *http.Request) {
	var req ritReq
	if !decode(w, r, &req) {
		return
	}
	for i, n := range ritNames {
		if strings.EqualFold(n, req.Select) {
			s.run(w, func(sess *rig.Session) (any, error) { return map[string]string{"select": n}, sess.SetRITSelect(i) })
			return
		}
	}
	badRequest(w, `select must be "off", "on" or "subdial"`)
}

func (s *Server) getPTT(w http.ResponseWriter, _ *http.Request) {
	s.run(w, func(sess *rig.Session) (any, error) {
		on, err := sess.GetPTT()
		return map[string]any{"on": on, "transmit_enabled": s.rig.TransmitAllowed()}, err
	})
}

func (s *Server) putPTT(w http.ResponseWriter, r *http.Request) {
	var req pttReq
	if !decode(w, r, &req) {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) { return map[string]bool{"on": req.On}, sess.SetPTT(req.On) })
}

// --- memory / ops / scan ------------------------------------------------------------

func chParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	ch, err := strconv.Atoi(r.PathValue("ch"))
	if err != nil || ch < rig.MemFirst || ch > rig.CallChan {
		badRequest(w, "channel must be 1-99, 100-105 (edges) or 106 (call)")
		return 0, false
	}
	return ch, true
}

func (s *Server) putMemSelect(w http.ResponseWriter, r *http.Request) {
	var req memSelectReq
	if !decode(w, r, &req) {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]int{"channel": req.Channel}, sess.SetMem(rig.VFOCurr, req.Channel)
	})
}

// putMemory stores the current VFO into the channel.
func (s *Server) putMemory(w http.ResponseWriter, r *http.Request) {
	ch, ok := chParam(w, r)
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]any{"channel": ch, "stored": true}, sess.WriteMemory(rig.VFOCurr, ch)
	})
}

func (s *Server) recallMemory(w http.ResponseWriter, r *http.Request) {
	ch, ok := chParam(w, r)
	if !ok {
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]any{"channel": ch, "recalled": true}, sess.RecallMemory(rig.VFOCurr, ch)
	})
}

func (s *Server) deleteMemory(w http.ResponseWriter, r *http.Request) {
	ch, ok := chParam(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("confirm") != "true" {
		badRequest(w, "clearing a memory channel erases it; repeat with ?confirm=true")
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]any{"channel": ch, "cleared": true}, sess.ClearMemory(rig.VFOCurr, ch)
	})
}

func (s *Server) postVFOOp(w http.ResponseWriter, r *http.Request) {
	var req opReq
	if !decode(w, r, &req) {
		return
	}
	v, ok := vfoParam(w, req.VFO)
	if !ok {
		return
	}
	op := rig.ParseVFOOp(strings.ToUpper(req.Op))
	if op == 0 {
		badRequest(w, "op must be CPY, XCHG, FROM_VFO, TO_VFO or MCL")
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) { return map[string]string{"op": op.String()}, sess.VFOOp(v, op) })
}

func (s *Server) postScan(w http.ResponseWriter, r *http.Request) {
	var req opReq
	if !decode(w, r, &req) {
		return
	}
	op := rig.ParseScan(strings.ToUpper(req.Op))
	if op == 0 {
		badRequest(w, "op must be MEM or STOP")
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		return map[string]string{"op": op.String()}, sess.Scan(rig.VFOCurr, op, 0)
	})
}

// --- satellite ------------------------------------------------------------------------

func (s *Server) getSatellite(w http.ResponseWriter, _ *http.Request) {
	s.run(w, func(sess *rig.Session) (any, error) {
		on, err := sess.GetFunc(rig.VFOCurr, "SATMODE")
		if err != nil {
			return nil, err
		}
		snap := s.rig.Snapshot()
		return map[string]any{"sat_mode": on, "main": snap.VFOs["Main"], "sub": snap.VFOs["Sub"]}, nil
	})
}

// putSatellite applies an ad-hoc satellite setup (same schema as a satellite
// preset) without storing it.
func (s *Server) putSatellite(w http.ResponseWriter, r *http.Request) {
	var cfg preset.Satellite
	if !decode(w, r, &cfg) {
		return
	}
	p := preset.Preset{Name: "adhoc", Kind: preset.KindSatellite, Satellite: &cfg}
	s.applyAndWrite(w, p)
}

func (s *Server) applyAndWrite(w http.ResponseWriter, p preset.Preset) {
	if err := p.Validate(); err != nil {
		badRequest(w, err.Error())
		return
	}
	steps, err := p.Apply(s.rig)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"applied": p.Name, "steps": steps, "state": s.rig.Snapshot()})
}

// --- presets ----------------------------------------------------------------------------

func (s *Server) listPresets(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.presets.List())
}

func (s *Server) getPreset(w http.ResponseWriter, r *http.Request) {
	p, ok := s.presets.Get(r.PathValue("name"))
	if !ok {
		writeJSON(w, 404, errorBody{Error: "no such preset", Code: "ENOENT"})
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) putPreset(w http.ResponseWriter, r *http.Request) {
	var p preset.Preset
	if !decode(w, r, &p) {
		return
	}
	if p.Name == "" {
		p.Name = r.PathValue("name")
	}
	if p.Name != r.PathValue("name") {
		badRequest(w, "name in the body must match the URL")
		return
	}
	if err := s.presets.Put(p); err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) deletePreset(w http.ResponseWriter, r *http.Request) {
	ok, err := s.presets.Delete(r.PathValue("name"))
	if err != nil {
		writeJSON(w, 500, errorBody{Error: err.Error(), Code: "EIO", Hamlib: -int(rig.EIO)})
		return
	}
	if !ok {
		writeJSON(w, 404, errorBody{Error: "no such preset", Code: "ENOENT"})
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Server) applyPreset(w http.ResponseWriter, r *http.Request) {
	p, ok := s.presets.Get(r.PathValue("name"))
	if !ok {
		writeJSON(w, 404, errorBody{Error: "no such preset", Code: "ENOENT"})
		return
	}
	s.applyAndWrite(w, p)
}

// --- raw CI-V ------------------------------------------------------------------------------

func (s *Server) postCIV(w http.ResponseWriter, r *http.Request) {
	var req civReq
	if !decode(w, r, &req) {
		return
	}
	frame, err := hex.DecodeString(strings.NewReplacer(" ", "", ":", "", "0x", "", "0X", "").Replace(req.Frame))
	if err != nil {
		badRequest(w, "frame must be hex bytes, e.g. \"FE FE 60 E0 03 FD\"")
		return
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		reply, err := sess.SendRaw(frame)
		return map[string]string{"reply": strings.ToUpper(hexSpaced(reply))}, err
	})
}

func hexSpaced(b []byte) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = hex.EncodeToString([]byte{x})
	}
	return strings.Join(parts, " ")
}
