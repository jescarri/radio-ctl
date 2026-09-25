package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// bus is the narrow interface the API uses to subscribe to live rig events for
// WebSocket streaming. *rig.Bus (via Rig.Bus()) satisfies it; a nil value
// disables streaming (the state hello still works).
type bus interface {
	Subscribe(rig.Handler) rig.Subscription
}

// Server is the HTTP + WebSocket control-plane surface (T5). It is a thin layer
// over rig.Command, so it shares one authoritative state engine with the
// rigctld wire surface.
type Server struct {
	cmd rig.Command
	evs bus
	hub *hub
	log *slog.Logger
	mux *http.ServeMux

	pollMu   sync.Mutex
	pollStop chan struct{} // non-nil while the meter poller is running
}

// New builds a Server over cmd. b may be nil to disable WebSocket event
// streaming (the state snapshot is still served). log may be nil for the default.
func New(cmd rig.Command, b bus, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{cmd: cmd, evs: b, hub: newHub(log, func() stateSnapshot { return buildSnapshot(cmd) }), log: log, mux: http.NewServeMux()}
	s.routes()

	// Bridge the rig event bus to the WS hub (state change / PTT / DCD / meter).
	if b != nil {
		b.Subscribe(func(ev rig.Event) { s.onEvent(ev) })
	}
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", s.handleHealthz)
	m.HandleFunc("GET /api/v1/state", s.handleState)
	m.HandleFunc("GET /api/v1/freq", s.handleGetFreq)
	m.HandleFunc("POST /api/v1/freq", s.handleSetFreq)
	m.HandleFunc("GET /api/v1/mode", s.handleGetMode)
	m.HandleFunc("POST /api/v1/mode", s.handleSetMode)
	m.HandleFunc("POST /api/v1/ptt", s.handlePTT)
	m.HandleFunc("GET /api/v1/dcd", s.handleDCD)
	m.HandleFunc("GET /api/v1/meters", s.handleMeters)
	m.HandleFunc("GET /api/v1/mem", s.handleGetMem)
	m.HandleFunc("POST /api/v1/mem", s.handleSetMem)
	m.HandleFunc("GET /api/v1/satellite", s.handleGetSatellite)
	m.HandleFunc("POST /api/v1/satellite", s.handleSetSatellite)
	m.HandleFunc("GET /api/v1/bandscope", s.handleGetBandscope)
	m.HandleFunc("POST /api/v1/bandscope", s.handleSetBandscope)
	m.HandleFunc("GET /api/v1/memory", s.handleGetMemory)
	m.HandleFunc("POST /api/v1/memory", s.handleImportMemory)
	m.HandleFunc("DELETE /api/v1/memory", s.handleClearMemory)
	m.HandleFunc("/ws", s.hub.handleWS)
}

// Handler returns the HTTP handler for embedding in an http.Server.
func (s *Server) Handler() http.Handler { return s.mux }

// StartMeterPolling begins a background poller that reads S/SWR/ALC/COMP every
// interval and publishes them to WebSocket subscribers (D7/D9). Each read is a
// LOW-priority request on the writer queue, so active VFO-control writes
// (Gpredict-style continuous set_freq) always jump ahead — the poller yields
// rather than starves control traffic. Idempotent; interval defaults to 1s.
func (s *Server) StartMeterPolling(interval time.Duration) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	if s.pollStop != nil {
		return // already running
	}
	if interval <= 0 {
		interval = time.Second
	}
	stop := make(chan struct{})
	s.pollStop = stop
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				// Each GetMeter publishes a MeterEvent on the bus; the bridge
				// forwards it to all WS subscribers. Reads are low priority.
				for _, m := range []rig.Meter{rig.MeterSQL, rig.MeterSWR, rig.MeterALC, rig.MeterCOMP} {
					if _, err := s.cmd.GetMeter(m); err != nil && s.log != nil {
						s.log.Debug("meter poll", "meter", m, "err", err.Error())
					}
				}
			}
		}
	}()
}

// StopMeterPolling stops the background meter poller (idempotent).
func (s *Server) StopMeterPolling() {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	if s.pollStop != nil {
		close(s.pollStop)
		s.pollStop = nil
	}
}

// Close stops background work (the meter poller). Safe to call more than once.
func (s *Server) Close() { s.StopMeterPolling() }

// onEvent forwards one rig event to all WS subscribers as a JSON "event" frame.
func (s *Server) onEvent(ev rig.Event) {
	frame, err := json.Marshal(wsMessage{Type: "event", Data: ev})
	if err != nil {
		return
	}
	s.hub.broadcast(frame)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr maps a rig-side failure (NAK / PTT blocked / not implemented) to an
// HTTP 502 with the error message. Client input errors are handled inline as 400.
func writeErr(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

func decodeBody(r *http.Request, v any) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return errors.New("empty body")
	}
	if derr := json.Unmarshal(b, v); derr != nil {
		return derr
	}
	return nil
}

func bankParam(r *http.Request) rig.VFO {
	switch r.URL.Query().Get("bank") {
	case "A":
		return rig.VFOA
	case "B":
		return rig.VFOMB
	case "SUB":
		return rig.VFOSub
	default:
		return rig.VFOMain
	}
}

// --- handlers ---

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, buildSnapshot(s.cmd))
}

func (s *Server) handleGetFreq(w http.ResponseWriter, r *http.Request) {
	hz, err := s.cmd.GetFreq(bankParam(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]uint64{"hz": hz})
}

func (s *Server) handleSetFreq(w http.ResponseWriter, r *http.Request) {
	var req freqReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	vfo := rig.VFOMain
	if req.Bank != nil {
		vfo = bankName(*req.Bank)
	}
	if err := s.cmd.SetFreq(vfo, req.Hz); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]uint64{"hz": req.Hz})
}

func (s *Server) handleGetMode(w http.ResponseWriter, r *http.Request) {
	m, pb, err := s.cmd.GetMode(bankParam(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": modeName(m), "passband": pb})
}

func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	var req modeReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	m, ok := modeByName(req.Mode)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown mode " + req.Mode})
		return
	}
	pb := 2 // IC-910 default narrow passband (2-width rig).
	if req.Passband != nil {
		pb = *req.Passband
	}
	vfo := rig.VFOMain
	if req.Bank != nil {
		vfo = bankName(*req.Bank)
	}
	if err := s.cmd.SetMode(vfo, m, pb); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": modeName(m), "passband": pb})
}

func (s *Server) handlePTT(w http.ResponseWriter, r *http.Request) {
	var req pttReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	if err := s.cmd.SetPTT(req.On); err != nil {
		writeErr(w, err) // PTT blocked → 502 with the policy message.
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ptt": req.On})
}

func (s *Server) handleDCD(w http.ResponseWriter, _ *http.Request) {
	on, err := s.cmd.GetDCD()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"dcd": on})
}

func (s *Server) handleMeters(w http.ResponseWriter, _ *http.Request) {
	snap := buildSnapshot(s.cmd)
	writeJSON(w, http.StatusOK, snap.Meters)
}

func (s *Server) handleGetMem(w http.ResponseWriter, _ *http.Request) {
	n, err := s.cmd.GetMem()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"mem": n})
}

func (s *Server) handleSetMem(w http.ResponseWriter, r *http.Request) {
	var req memReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	if err := s.cmd.SetMem(req.Mem); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"mem": req.Mem})
}

// Satellite endpoints (T12/D2): uplink/downlink pairing over rig.Command.
func (s *Server) handleGetSatellite(w http.ResponseWriter, _ *http.Request) {
	pair, err := s.cmd.GetSatellitePair()
	if err != nil {
		writeErr(w, err)
		return
	}
	satMode, _ := s.cmd.GetSatMode()
	writeJSON(w, http.StatusOK, satelliteState{
		SatMode:    satMode,
		UplinkHz:   pair.UplinkHz,
		UpMode:     modeName(pair.UplinkMode),
		DownlinkHz: pair.DownlinkHz,
		DownMode:   modeName(pair.DownlinkMode),
	})
}

func (s *Server) handleSetSatellite(w http.ResponseWriter, r *http.Request) {
	var req satelliteReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: " + err.Error()})
		return
	}
	pair := rig.SatellitePair{}
	if req.DownlinkHz != nil {
		pair.DownlinkHz = *req.DownlinkHz
	}
	if m, ok := modeByName(req.DownMode); ok && req.DownMode != "" {
		pair.DownlinkMode = m
	}
	if req.UplinkHz != nil {
		pair.UplinkHz = *req.UplinkHz
	}
	if m, ok := modeByName(req.UpMode); ok && req.UpMode != "" {
		pair.UplinkMode = m
	}
	if err := s.cmd.SetSatellitePair(pair); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "configured"})
}

const bandscopeNote = "IC-910 has a simple spectrum panel, not a true waterfall (D3)."

func (s *Server) handleGetBandscope(w http.ResponseWriter, _ *http.Request) {
	on, err := s.cmd.GetBandScope()
	if err != nil {
		writeErr(w, err)
		return
	}
	sweep, _ := s.cmd.GetSweepInterval()
	writeJSON(w, http.StatusOK, bandscopeState{On: on, SweepSec: sweep, Note: bandscopeNote})
}

func (s *Server) handleSetBandscope(w http.ResponseWriter, r *http.Request) {
	var req bandscopeReq
	if err := decodeBody(r, &req); err != nil || req.On == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: on is required"})
		return
	}
	if req.SweepSec != nil {
		if err := s.cmd.SetSweepInterval(*req.SweepSec); err != nil {
			writeErr(w, err)
			return
		}
	}
	if err := s.cmd.SetBandScope(*req.On); err != nil {
		writeErr(w, err)
		return
	}
	sweep, _ := s.cmd.GetSweepInterval()
	writeJSON(w, http.StatusOK, bandscopeState{On: *req.On, SweepSec: sweep, Note: bandscopeNote})
}

// --- memory manager (T15, D4/D10) ---

// memEntryAPI is the JSON shape for memory records: mode as a name string.
type memEntryAPI struct {
	Channel int    `json:"channel"`
	FreqHz  uint64 `json:"freq_hz"`
	Mode    string `json:"mode,omitempty"` // "LSB"|"USB"|"CW"|"FM"
	Blank   bool   `json:"blank"`
}

func toMemAPI(e rig.MemEntry) memEntryAPI {
	return memEntryAPI{Channel: e.Channel, FreqHz: e.Freq, Mode: modeName(e.Mode), Blank: e.Blank}
}

func (s *Server) handleGetMemory(w http.ResponseWriter, _ *http.Request) {
	table := s.cmd.MemoryTable()
	out := make([]memEntryAPI, 0, len(table))
	for _, e := range table {
		out = append(out, toMemAPI(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": out})
}

func (s *Server) handleImportMemory(w http.ResponseWriter, r *http.Request) {
	var in []memEntryAPI
	if err := decodeBody(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request: expected a JSON array of memory entries"})
		return
	}
	for _, e := range in {
		entry := rig.MemEntry{Channel: e.Channel, Freq: e.FreqHz, Blank: e.Blank}
		if e.Mode != "" {
			m, ok := modeByName(e.Mode)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown mode " + e.Mode})
				return
			}
			entry.Mode = m
		}
		if err := s.cmd.WriteMemEntry(e.Channel, entry); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": len(in)})
}

func (s *Server) handleClearMemory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, perr := strconv.Atoi(q.Get("channel"))
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "channel is required"})
		return
	}
	confirm := q.Get("confirm") == "true"
	if err := s.cmd.ClearMemChannel(n, confirm); err != nil {
		if !confirm {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "confirmation required (channel will be erased)"})
			return
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": n})
}

// --- small token↔enum helpers (local to the API layer) ---

func bankName(s string) rig.VFO {
	switch s {
	case "A":
		return rig.VFOA
	case "B":
		return rig.VFOMB
	case "SUB":
		return rig.VFOSub
	default:
		return rig.VFOMain
	}
}

func modeByName(s string) (civ.Mode, bool) {
	switch s {
	case "LSB", "AM":
		return civ.ModeLSB, true
	case "USB":
		return civ.ModeUSB, true
	case "CW":
		return civ.ModeCW, true
	case "FM":
		return civ.ModeFM, true
	default:
		return 0, false
	}
}

