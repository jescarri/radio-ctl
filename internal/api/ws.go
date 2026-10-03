package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// WebSocket protocol (all frames are JSON text):
//
//	server -> client
//	  {"type":"hello",    "data":{"info":{…}, "state":{…}}}   on connect
//	  {"type":"event",    "data":{"kind":"freq", …}}           every radio change
//	  {"type":"tracking", "data":{"state":"tracking", …}}      satellite tracker, every second while active
//	  {"type":"audio",    "data":{"bands":[…], "tx":{…}, …}}   audio hub meters and gates, ~10 Hz
//	  {"type":"tx",       "data":{"enabled":…, "lease":…}}     TX arbiter settings changed
//	  {"type":"response", "id":…, "status":200, "body":{…}}    reply to a request
//	  {"type":"pong"}
//	client -> server
//	  {"type":"request", "id":1, "method":"PUT", "path":"/api/v1/freq",
//	   "body":{"vfo":"Main","hz":145500000}}
//	  {"type":"ping"}
//
// Requests are served by the REST handlers, so every endpoint is available
// over the socket with identical semantics. Events are pushed for changes from
// any client (rigctld, REST, WebSocket) and for front-panel changes the radio
// broadcasts ("source":"radio").

type wsIn struct {
	Type   string          `json:"type"`
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Path   string          `json:"path,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
}

type wsOut struct {
	Type   string          `json:"type"`
	ID     json.RawMessage `json:"id,omitempty"`
	Status int             `json:"status,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	Data   any             `json:"data,omitempty"`
}

type hub struct {
	srv *Server
	log *slog.Logger
	up  websocket.Upgrader

	mu      sync.Mutex
	clients map[*wsClient]struct{}
}

type wsClient struct {
	conn *websocket.Conn
	send chan []byte
}

func newHub(s *Server, log *slog.Logger) *hub {
	return &hub{
		srv:     s,
		log:     log,
		clients: map[*wsClient]struct{}{},
		up: websocket.Upgrader{
			ReadBufferSize: 4096, WriteBufferSize: 4096,
			// Any origin on a receive-only LAN control plane; same-origin
			// once the transmitter is reachable (Options.EnforceOrigin).
			CheckOrigin: s.originOK,
		},
	}
}

// publish forwards a rig event to every client.
func (h *hub) publish(ev rig.Event) { h.broadcast("event", ev) }

// broadcast sends {"type":typ,"data":data} to every client. Slow clients are
// dropped rather than allowed to stall the radio's event path.
func (h *hub) broadcast(typ string, data any) {
	b, err := json.Marshal(wsOut{Type: typ, Data: data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- b:
		default:
			delete(h.clients, c)
			close(c.send)
			h.log.Warn("ws: dropping slow client")
		}
	}
}

func (h *hub) clientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *hub) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsClient{conn: conn, send: make(chan []byte, 256)}

	// Snapshot, queue the hello and register under the hub lock: publish also
	// holds it, so every change is either in the snapshot or delivered as an
	// event after the hello — none can fall in between.
	h.mu.Lock()
	hello, _ := json.Marshal(wsOut{Type: "hello", Data: map[string]any{
		"info":     h.infoMap(),
		"state":    h.srv.rig.Snapshot(),
		"tracking": h.srv.tracker.Status(),
		"audio":    h.srv.audioState(),
		"tx":       h.srv.txState(),
		"tnc":      h.srv.tncState(),
	}})
	c.send <- hello
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	done := make(chan struct{})
	go h.writePump(c, done)
	h.readPump(c)
	close(done)

	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	h.mu.Unlock()
	conn.Close()
}

func (h *hub) infoMap() map[string]any {
	o := h.srv.opts
	return map[string]any{"model": "IC-910", "version": o.Version, "device": o.Device, "read_only": o.ReadOnly,
		"transmit_enabled": h.srv.rig.TransmitAllowed()}
}

const (
	wsPongWait   = 90 * time.Second
	wsPingPeriod = 30 * time.Second
)

func (h *hub) writePump(c *wsClient, done <-chan struct{}) {
	t := time.NewTicker(wsPingPeriod)
	defer t.Stop()
	for {
		select {
		case b, ok := <-c.send:
			if !ok {
				return
			}
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		case <-t.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-done:
			return
		}
	}
}

func (h *hub) readPump(c *wsClient) {
	c.conn.SetReadLimit(64 << 10)
	c.conn.SetReadDeadline(time.Now().Add(wsPongWait))
	c.conn.SetPongHandler(func(string) error { return c.conn.SetReadDeadline(time.Now().Add(wsPongWait)) })
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		c.conn.SetReadDeadline(time.Now().Add(wsPongWait))
		var in wsIn
		if err := json.Unmarshal(msg, &in); err != nil {
			h.reply(c, wsOut{Type: "response", Status: 400, Body: mustJSON(errorBody{Error: "invalid JSON", Code: "EINVAL", Hamlib: -1})})
			continue
		}
		switch in.Type {
		case "ping":
			h.reply(c, wsOut{Type: "pong"})
		case "request":
			h.reply(c, h.serveRequest(in))
		default:
			h.reply(c, wsOut{Type: "response", ID: in.ID, Status: 400, Body: mustJSON(errorBody{Error: `type must be "request" or "ping"`, Code: "EINVAL", Hamlib: -1})})
		}
	}
}

// serveRequest runs one RPC through the REST mux.
func (h *hub) serveRequest(in wsIn) wsOut {
	bad := func(msg string) wsOut {
		return wsOut{Type: "response", ID: in.ID, Status: 400, Body: mustJSON(errorBody{Error: msg, Code: "EINVAL", Hamlib: -1})}
	}
	method := strings.ToUpper(in.Method)
	switch method {
	case "":
		method = http.MethodGet
	case http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete:
	default:
		return bad("method must be GET, PUT, POST or DELETE")
	}
	if !strings.HasPrefix(in.Path, "/api/") {
		return bad("path must start with /api/")
	}
	var body []byte
	if len(in.Body) > 0 {
		body = in.Body
	}
	// http.NewRequest (not httptest.NewRequest, which panics on bad input).
	req, err := http.NewRequest(method, "http://ws.local"+in.Path, bytes.NewReader(body))
	if err != nil {
		return bad("invalid request: " + err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.srv.mux.ServeHTTP(rec, req)
	return wsOut{Type: "response", ID: in.ID, Status: rec.Code, Body: json.RawMessage(bytes.TrimSpace(rec.Body.Bytes()))}
}

func (h *hub) reply(c *wsClient, out wsOut) {
	b, err := json.Marshal(out)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[c]; !ok {
		return
	}
	select {
	case c.send <- b:
	default:
	}
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
