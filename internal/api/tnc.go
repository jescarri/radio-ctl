package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tnc"
)

// TNC and APRS endpoints (ADR-0001):
//
//	GET  /api/v1/tnc                         status, profiles, receive levels
//	PUT  /api/v1/tnc                         {"enabled":true,"profile":"aprs-1200","main_hz":144390000,"sub_hz":0}
//	                                         start / switch / stop Direwolf; frequencies are saved per profile
//	POST /api/v1/tnc/tune                    set the radio up for the running profile again
//	GET  /api/v1/tnc/log                     Direwolf's recent output
//	GET  /api/v1/tnc/frames?since=&limit=    monitor (decoded frames, newest last)
//	POST /api/v1/tnc/send                    {"info":"…","path":["WIDE1-1"]}  raw APRS packet
//	POST /api/v1/tnc/beacon                  {"comment":"…","symbol":"/-"}    station position
//	GET  /api/v1/tnc/sessions                connected-mode sessions with their screens
//	POST /api/v1/tnc/sessions                {"remote":"W1AW-1","via":["RELAY"]}
//	POST /api/v1/tnc/sessions/{remote}/send  {"text":"…"}
//	POST /api/v1/tnc/sessions/{remote}/disconnect
//	DELETE /api/v1/tnc/sessions/{remote}     forget a closed session
//	GET  /api/v1/aprs/stations?since=2h      station database (newest first)
//	GET  /api/v1/aprs/stations/{call}?track=24h
//	GET  /api/v1/aprs/messages?peer=&since=  messages (oldest first)
//	POST /api/v1/aprs/messages               {"to":"W1AW","text":"…"}
//	DELETE /api/v1/aprs/messages/{id}        give up an outbound message

func (s *Server) tncRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/tnc", s.getTNC)
	m.HandleFunc("PUT /api/v1/tnc", s.putTNC)
	m.HandleFunc("POST /api/v1/tnc/tune", s.postTNCTune)
	m.HandleFunc("GET /api/v1/tnc/log", s.getTNCLog)
	m.HandleFunc("GET /api/v1/tnc/frames", s.getTNCFrames)
	m.HandleFunc("POST /api/v1/tnc/send", s.postTNCSend)
	m.HandleFunc("POST /api/v1/tnc/beacon", s.postTNCBeacon)
	m.HandleFunc("GET /api/v1/tnc/sessions", s.getSessions)
	m.HandleFunc("POST /api/v1/tnc/sessions", s.postSession)
	m.HandleFunc("POST /api/v1/tnc/sessions/{remote}/send", s.postSessionSend)
	m.HandleFunc("POST /api/v1/tnc/sessions/{remote}/disconnect", s.postSessionDisconnect)
	m.HandleFunc("DELETE /api/v1/tnc/sessions/{remote}", s.deleteSession)
	m.HandleFunc("GET /api/v1/aprs/stations", s.getStations)
	m.HandleFunc("GET /api/v1/aprs/stations/{call}", s.getAPRSStation)
	m.HandleFunc("GET /api/v1/aprs/messages", s.getMessages)
	m.HandleFunc("POST /api/v1/aprs/messages", s.postMessage)
	m.HandleFunc("DELETE /api/v1/aprs/messages/{id}", s.deleteMessage)
}

func conflict(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "ESTATE", Hamlib: -11})
}

func (s *Server) tncOff(w http.ResponseWriter) bool {
	if s.opts.TNC == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the TNC needs audio: start radio-ctl with --audio-capture", Code: "ENAVAIL", Hamlib: -11})
		return true
	}
	return false
}

// tncState is GET /api/v1/tnc (and the WebSocket hello).
func (s *Server) tncState() any {
	if s.opts.TNC == nil {
		return tnc.Status{Available: false, State: tnc.StateStopped, Profiles: tnc.Profiles}
	}
	return s.opts.TNC.Status()
}

func (s *Server) getTNC(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.tncState()) }

func (s *Server) putTNC(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		Enabled *bool   `json:"enabled"`
		Profile string  `json:"profile"`
		MainHz  *uint64 `json:"main_hz"`
		SubHz   *uint64 `json:"sub_hz"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.MainHz != nil || req.SubHz != nil {
		prof := req.Profile
		if prof == "" {
			prof = s.opts.TNC.Status().Profile
		}
		cur := s.opts.TNC.Status().AllFreqs[prof]
		if req.MainHz != nil {
			cur.MainHz = *req.MainHz
		}
		if req.SubHz != nil {
			cur.SubHz = *req.SubHz
		}
		if err := s.opts.TNC.SetFrequencies(prof, cur); err != nil {
			badRequest(w, err.Error())
			return
		}
		if req.Enabled == nil {
			writeJSON(w, 200, s.opts.TNC.Status())
			return
		}
	}
	on := req.Enabled == nil || *req.Enabled
	if !on {
		s.opts.TNC.Stop()
	} else if err := s.opts.TNC.Start(req.Profile); err != nil {
		if strings.Contains(err.Error(), "unknown profile") {
			badRequest(w, err.Error())
			return
		}
		conflict(w, err)
		return
	}
	writeJSON(w, 200, s.opts.TNC.Status())
}

func (s *Server) postTNCTune(w http.ResponseWriter, _ *http.Request) {
	if s.tncOff(w) {
		return
	}
	if err := s.opts.TNC.Tune(); err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, s.opts.TNC.Status())
}

func (s *Server) getTNCLog(w http.ResponseWriter, _ *http.Request) {
	if s.tncOff(w) {
		return
	}
	writeJSON(w, 200, map[string]any{"lines": s.opts.TNC.Log()})
}

func (s *Server) getTNCFrames(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, 200, map[string]any{"frames": s.opts.TNC.Frames(since, limit)})
}

func (s *Server) postTNCSend(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		Info string   `json:"info"`
		Path []string `json:"path"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Info == "" || len(req.Info) > 256 {
		badRequest(w, "info must be 1–256 characters")
		return
	}
	fi, err := s.opts.TNC.SendUI(req.Info, req.Path)
	if err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, fi)
}

func (s *Server) postTNCBeacon(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		Comment string `json:"comment"`
		Symbol  string `json:"symbol"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Comment) > 43 {
		badRequest(w, "comment longer than 43 characters")
		return
	}
	fi, err := s.opts.TNC.Beacon(req.Comment, req.Symbol)
	if err != nil {
		if errors.Is(err, store.ErrNoStation) {
			conflict(w, errors.New("set the station location first (Tracking page)"))
			return
		}
		conflict(w, err)
		return
	}
	writeJSON(w, 200, fi)
}

func (s *Server) getSessions(w http.ResponseWriter, _ *http.Request) {
	if s.tncOff(w) {
		return
	}
	writeJSON(w, 200, map[string]any{"sessions": s.opts.TNC.Sessions()})
}

func (s *Server) postSession(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		Remote string   `json:"remote"`
		Via    []string `json:"via"`
	}
	if !decode(w, r, &req) {
		return
	}
	sess, err := s.opts.TNC.Connect(req.Remote, req.Via)
	if err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, sess)
}

func (s *Server) postSessionSend(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Text) > 2048 {
		badRequest(w, "text longer than 2048 characters")
		return
	}
	if err := s.opts.TNC.SendSession(r.PathValue("remote"), req.Text); err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"sent": true})
}

func (s *Server) postSessionDisconnect(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	if err := s.opts.TNC.Disconnect(r.PathValue("remote")); err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	if err := s.opts.TNC.CloseSession(r.PathValue("remote")); err != nil {
		conflict(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sinceParam accepts a duration ("2h") or an RFC 3339 time; empty = default.
func sinceParam(v string, def time.Duration) (time.Time, bool) {
	if v == "" {
		if def == 0 {
			return time.Time{}, true
		}
		return time.Now().Add(-def), true
	}
	if d, err := time.ParseDuration(v); err == nil && d > 0 {
		return time.Now().Add(-d), true
	}
	t, err := time.Parse(time.RFC3339, v)
	return t, err == nil
}

func (s *Server) getStations(w http.ResponseWriter, r *http.Request) {
	since, ok := sinceParam(r.URL.Query().Get("since"), 24*time.Hour)
	if !ok {
		badRequest(w, "since must be a duration (2h) or an RFC 3339 time")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	st, err := s.store.APRSStations(since, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"stations": st})
}

func (s *Server) getAPRSStation(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.APRSStation(r.PathValue("call"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 404, errorBody{Error: "station not heard", Code: "ENOENT", Hamlib: -1})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	since, ok := sinceParam(r.URL.Query().Get("track"), 24*time.Hour)
	if !ok {
		badRequest(w, "track must be a duration (24h) or an RFC 3339 time")
		return
	}
	track, err := s.store.APRSTrack(st.Call, since)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"station": st, "track": track})
}

func (s *Server) getMessages(w http.ResponseWriter, r *http.Request) {
	since, ok := sinceParam(r.URL.Query().Get("since"), 0)
	if !ok {
		badRequest(w, "since must be a duration (2h) or an RFC 3339 time")
		return
	}
	msgs, err := s.store.APRSMessages(r.URL.Query().Get("peer"), since)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"messages": msgs, "callsign": s.store.Callsign()})
}

func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	var req struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	if !decode(w, r, &req) {
		return
	}
	msg, err := s.opts.TNC.SendMessage(req.To, req.Text)
	if err != nil {
		if errors.Is(err, tnc.ErrNoCallsign) {
			conflict(w, err)
			return
		}
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, 200, msg)
}

func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request) {
	if s.tncOff(w) {
		return
	}
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	msg, err := s.opts.TNC.CancelMessage(id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 404, errorBody{Error: "no such message", Code: "ENOENT", Hamlib: -1})
		return
	}
	if err != nil {
		conflict(w, err)
		return
	}
	writeJSON(w, 200, msg)
}
