package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsClient is one connected WebSocket subscriber. send is a buffered channel;
// slow clients that cannot keep up are dropped (standard hub back-pressure).
type wsClient struct {
	conn  *websocket.Conn
	send  chan []byte
	hub   *hub
	ready bool // true after the initial state hello has been written
}

// hub fans out server→client messages to all connected WebSocket subscribers.
// It is goroutine-safe.
type hub struct {
	mu      sync.Mutex
	clients map[*wsClient]struct{}
	upgrader websocket.Upgrader
	snapshot func() stateSnapshot
	log     *slog.Logger
}

func newHub(log *slog.Logger, snapshot func() stateSnapshot) *hub {
	return &hub{
		clients: make(map[*wsClient]struct{}),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 4096,
			CheckOrigin:     func(*http.Request) bool { return true }, // local control plane
		},
		snapshot: snapshot,
		log:      log,
	}
}

func (h *hub) add(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *hub) remove(c *wsClient) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	h.mu.Unlock()
}

// broadcast delivers a pre-encoded JSON frame to every subscriber. Clients whose
// send buffer is full are dropped so one slow client cannot stall the others.
func (h *hub) broadcast(frame []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- frame:
		default:
			delete(h.clients, c)
			close(c.send)
			if h.log != nil {
				h.log.Warn("ws: dropping slow client")
			}
		}
	}
}

// handleWS upgrades the connection and runs the read/write pump for one client.
func (h *hub) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already wrote the error status.
	}

	c := &wsClient{conn: conn, send: make(chan []byte, 64), hub: h}
	h.add(c)
	defer h.remove(c)

	conn.SetReadLimit(8 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))

	// Send the initial state hello (best-effort; a failure just means the client
	// will rely on subsequent events).
	if h.snapshot != nil {
		if snap, err := json.Marshal(wsMessage{Type: "state", Data: h.snapshot()}); err == nil {
			_ = conn.WriteMessage(websocket.TextMessage, snap)
		}
	}

	done := make(chan struct{})
	defer close(done)

	// Read pump: we do not act on client messages (this is a read-only stream),
	// but we must keep reading to honor ping/pong and detect disconnects.
	go func() {
		for {
			_, _, rerr := conn.ReadMessage()
			if rerr != nil {
				return
			}
		}
	}()

	// Write pump: relay hub frames until the channel is closed or read ends.
	for {
		select {
		case frame, ok := <-c.send:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if werr := conn.WriteMessage(websocket.TextMessage, frame); werr != nil {
				return
			}
		case <-done:
			return
		}
	}
}
