package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rtc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// Audio and transmit endpoints (ADR-0002):
//
//	GET    /api/v1/audio                 hub status, gates, meters, sessions
//	PUT    /api/v1/audio/gate/{band}     {"mode":"auto"|"open"}  per-band gate override
//	POST   /api/v1/audio/session         SDP offer → answer (WHEP-style; application/sdp or JSON {"sdp":…})
//	DELETE /api/v1/audio/session/{id}    hang up
//	GET    /api/v1/tx                    TX arbiter status
//	PUT    /api/v1/tx                    {"enabled":bool, "tnc_enabled":bool, "callsign":"…"}
//
// The WebSocket also pushes {"type":"audio","data":<status>} about ten
// times a second while the hub runs, and TX grants/denials as "tx" events.

func (s *Server) audioRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/audio", s.getAudio)
	m.HandleFunc("PUT /api/v1/audio/gate/{band}", s.putAudioGate)
	m.HandleFunc("POST /api/v1/audio/session", s.postAudioSession)
	m.HandleFunc("DELETE /api/v1/audio/session/{id}", s.deleteAudioSession)
	m.HandleFunc("GET /api/v1/tx", s.getTX)
	m.HandleFunc("PUT /api/v1/tx", s.putTX)
}

func (s *Server) audioDisabled(w http.ResponseWriter) bool {
	if s.opts.Audio == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "audio is disabled on this daemon (start with --audio-capture)", Code: "ENAVAIL", Hamlib: -11})
		return true
	}
	return false
}

// audioState is GET /api/v1/audio (and the WebSocket hello).
func (s *Server) audioState() map[string]any {
	if s.opts.Audio == nil {
		return map[string]any{"enabled": false}
	}
	out := map[string]any{"enabled": true, "status": s.opts.Audio.Status(), "webrtc": s.opts.RTC != nil}
	if s.opts.RTC != nil {
		out["sessions"] = s.opts.RTC.Sessions()
	}
	return out
}

func (s *Server) getAudio(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.audioState()) }

func (s *Server) putAudioGate(w http.ResponseWriter, r *http.Request) {
	if s.audioDisabled(w) {
		return
	}
	b, ok := audio.ParseBand(r.PathValue("band"))
	if !ok {
		badRequest(w, "band must be main or sub")
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !s.opts.Audio.SetOverride(b, req.Mode) {
		badRequest(w, `mode must be "auto" or "open"`)
		return
	}
	writeJSON(w, 200, s.opts.Audio.Status())
}

func (s *Server) postAudioSession(w http.ResponseWriter, r *http.Request) {
	if s.audioDisabled(w) {
		return
	}
	if s.opts.RTC == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "WebRTC is disabled (--webrtc-udp)", Code: "ENAVAIL", Hamlib: -11})
		return
	}
	rawSDP := strings.HasPrefix(r.Header.Get("Content-Type"), "application/sdp")
	var offer string
	if rawSDP {
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			badRequest(w, "reading offer: "+err.Error())
			return
		}
		offer = string(b)
	} else {
		var req struct {
			SDP string `json:"sdp"`
		}
		if !decode(w, r, &req) {
			return
		}
		offer = req.SDP
	}
	if !strings.HasPrefix(strings.TrimSpace(offer), "v=0") {
		badRequest(w, "body must be an SDP offer")
		return
	}
	id, answer, err := s.opts.RTC.Offer(r.Context(), offer, r.RemoteAddr)
	switch {
	case errors.Is(err, rtc.ErrTooMany):
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: err.Error(), Code: "EBUSY", Hamlib: -11})
		return
	case err != nil:
		badRequest(w, err.Error())
		return
	}
	loc := "/api/v1/audio/session/" + id
	w.Header().Set("Location", loc)
	if rawSDP {
		w.Header().Set("Content-Type", "application/sdp")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, answer)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "type": "answer", "sdp": answer, "location": loc})
}

func (s *Server) deleteAudioSession(w http.ResponseWriter, r *http.Request) {
	if s.opts.RTC == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: rtc.ErrNotFound.Error(), Code: "ENOENT", Hamlib: -1})
		return
	}
	if err := s.opts.RTC.Hangup(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error(), Code: "ENOENT", Hamlib: -1})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// txState is GET /api/v1/tx.
func (s *Server) txState() any {
	if s.opts.TX == nil {
		why := "audio is disabled on this daemon (--audio-capture)"
		if s.opts.Audio != nil {
			why = "no TX audio device: start the daemon with --audio-playback (e.g. hw:CARD=CODEC)"
		}
		return map[string]any{"available": false, "allow_transmit": s.rig.TransmitAllowed(), "callsign": s.store.Callsign(), "blocked": why}
	}
	return struct {
		Available bool `json:"available"`
		txarb.Status
	}{true, s.opts.TX.Status()}
}

func (s *Server) getTX(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.txState()) }

func (s *Server) putTX(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled    *bool   `json:"enabled"`
		TNCEnabled *bool   `json:"tnc_enabled"`
		Callsign   *string `json:"callsign"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Callsign != nil {
		if _, err := s.store.PutCallsign(*req.Callsign); err != nil {
			var ve *store.ValidationError
			if errors.As(err, &ve) {
				badRequest(w, ve.Error())
				return
			}
			writeErr(w, err)
			return
		}
		s.changed("settings", "updated", 0)
	}
	if req.Enabled != nil || req.TNCEnabled != nil {
		if s.opts.TX == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "transmit audio is not available on this daemon", Code: "ENAVAIL", Hamlib: -11})
			return
		}
		if req.Enabled != nil {
			s.opts.TX.SetEnabled(*req.Enabled)
		}
		if req.TNCEnabled != nil {
			s.opts.TX.SetTNCEnabled(*req.TNCEnabled)
		}
	}
	st := s.txState()
	s.hub.broadcast("tx", st)
	writeJSON(w, 200, st)
}

// --- origin check ---------------------------------------------------------------------

// originOK is the CSRF guard ADR-0002 requires once the transmitter is
// reachable from the browser: a request carrying an Origin must come from the
// page's own origin (or an --allowed-origins entry). Requests without Origin
// (curl, rigctl-style tools, same-origin GETs) pass.
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || !s.opts.EnforceOrigin {
		return true
	}
	for _, a := range s.opts.AllowedOrigins {
		if strings.EqualFold(a, o) {
			return true
		}
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	host := r.Host
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" && s.opts.TrustForwarded {
		host = fh
	}
	return strings.EqualFold(u.Host, host)
}

// guard wraps the mux with the origin check for state-changing requests.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && !s.originOK(r) {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "cross-origin request refused", Code: "EACCESS", Hamlib: -22})
			return
		}
		next.ServeHTTP(w, r)
	})
}
