// Package rtc is the browser audio transport (ADR-0002 §2): WebRTC through
// Pion (pure Go), signalled with one HTTP POST in the WHIP/WHEP style.
//
// Each session carries
//
//   - down: two audio tracks, "main" and "sub", from the hub, each behind
//     its band's squelch gate (silence while closed);
//   - up: an optional microphone track, decoded into the session's voice
//     TX source (only while the session holds the TX lease);
//   - a data channel "ptt": the browser sends {"ptt":true,"seq":n} every
//     100 ms while the button is held and {"ptt":false} on release; the
//     server answers {"type":"tx","state":"on|off|denied","reason":…}.
//
// The codec is G.711 µ-law (PCMU, 8 kHz): mandatory in every WebRTC stack,
// trivially pure Go, and ample for 300–3000 Hz radio audio on a LAN. Opus
// can replace it behind the same session code once a pure-Go port is proven
// (ADR-0002 §2, "Codec").
//
// PTT safety lives in internal/txarb: the dead-man (500 ms without a
// heartbeat), the time-out timer, and release on ICE disconnect are all
// server-side.
package rtc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// Config configures the Server.
type Config struct {
	// UDP is the single ICE port, host:port (":8443" = every interface).
	// Media never goes through the HTTP reverse proxy: open this UDP port
	// in the firewall for the LAN/tailnet.
	UDP string
	// PublicIPs, when set, replace the host candidates' addresses
	// (container/NAT deployments; --webrtc-public-ip).
	PublicIPs []string
	Hub       *audio.Hub
	// Arbiter grants voice TX; nil makes every session receive-only.
	Arbiter *txarb.Arbiter
	// MaxSessions caps concurrent listeners (default 4).
	MaxSessions int
	Log         *slog.Logger
}

// Server owns the Pion API and the sessions.
type Server struct {
	cfg  Config
	api  *webrtc.API
	log  *slog.Logger
	mux  ice.UDPMux
	conn net.PacketConn

	mu       sync.Mutex
	sessions map[string]*Session
}

// pcmu is the only codec offered, so both directions negotiate it.
var pcmu = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}

// NewServer binds the ICE UDP port and prepares the Pion API.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Hub == nil {
		return nil, errors.New("rtc: Config.Hub is required")
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = 4
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	s := &Server{cfg: cfg, log: cfg.Log, sessions: map[string]*Session{}}

	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: pcmu, PayloadType: 0}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	var se webrtc.SettingEngine
	host, portStr, err := net.SplitHostPort(cfg.UDP)
	if err != nil {
		return nil, fmt.Errorf("rtc: --webrtc-udp %q: %w", cfg.UDP, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 || (host == "" && port == 0) {
		return nil, fmt.Errorf("rtc: --webrtc-udp %q: bad port", cfg.UDP)
	}
	if host == "" {
		m, err := ice.NewMultiUDPMuxFromPort(port, ice.UDPMuxFromPortWithLoopback())
		if err != nil {
			return nil, fmt.Errorf("rtc: listen udp :%d: %w", port, err)
		}
		s.mux = m
	} else {
		c, err := net.ListenPacket("udp", cfg.UDP)
		if err != nil {
			return nil, fmt.Errorf("rtc: listen udp %s: %w", cfg.UDP, err)
		}
		s.conn = c
		s.mux = webrtc.NewICEUDPMux(nil, c)
	}
	se.SetICEUDPMux(s.mux)
	// Loopback candidates let a browser on the same host (and the tests)
	// connect; remote browsers just skip them.
	se.SetIncludeLoopbackCandidate(true)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	if len(cfg.PublicIPs) > 0 {
		if err := se.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{
			External: cfg.PublicIPs, AsCandidateType: webrtc.ICECandidateTypeHost,
		}); err != nil {
			return nil, fmt.Errorf("rtc: --webrtc-public-ip: %w", err)
		}
	}
	s.api = webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se))
	return s, nil
}

// Close ends every session and releases the UDP port.
func (s *Server) Close() {
	s.mu.Lock()
	ss := make([]*Session, 0, len(s.sessions))
	for _, x := range s.sessions {
		ss = append(ss, x)
	}
	s.mu.Unlock()
	for _, x := range ss {
		x.close("server shutdown")
	}
	if s.mux != nil {
		s.mux.Close()
	}
	if s.conn != nil {
		s.conn.Close()
	}
}

// SessionInfo describes a session for the API.
type SessionInfo struct {
	ID      string    `json:"id"`
	Remote  string    `json:"remote,omitempty"`
	State   string    `json:"state"`
	Since   time.Time `json:"since"`
	Mic     bool      `json:"mic"`
	Keyed   bool      `json:"keyed"`
	Dropped uint64    `json:"dropped_blocks"`
}

// Sessions lists active sessions.
func (s *Server) Sessions() []SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SessionInfo, 0, len(s.sessions))
	for _, x := range s.sessions {
		out = append(out, x.info())
	}
	return out
}

// ErrTooMany is returned when MaxSessions are active.
var ErrTooMany = errors.New("rtc: too many audio sessions")

// ErrNotFound is returned for an unknown session id.
var ErrNotFound = errors.New("rtc: no such audio session")

// Offer answers a browser SDP offer and starts the session. remote is the
// HTTP client address (for logs). It waits for ICE gathering, so the answer
// carries every candidate (no trickle).
func (s *Server) Offer(ctx context.Context, offerSDP, remote string) (id, answerSDP string, err error) {
	s.mu.Lock()
	n := len(s.sessions)
	s.mu.Unlock()
	if n >= s.cfg.MaxSessions {
		return "", "", ErrTooMany
	}
	pc, err := s.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", "", err
	}
	idb := make([]byte, 8)
	_, _ = rand.Read(idb)
	sess := &Session{
		id: hex.EncodeToString(idb), srv: s, pc: pc, remote: remote, since: time.Now(),
		log: s.log.With("audio_session", hex.EncodeToString(idb)), done: make(chan struct{}),
	}
	sess.owner = "voice:" + sess.id
	sess.voice = audio.NewVoiceSource(sess.owner)
	if err := sess.setup(ctx, offerSDP); err != nil {
		pc.Close()
		return "", "", err
	}
	s.mu.Lock()
	s.sessions[sess.id] = sess
	s.mu.Unlock()
	sess.start()
	sess.log.Info("audio: session started", "remote", remote, "mic", sess.hasMic())
	return sess.id, pc.LocalDescription().SDP, nil
}

// Hangup ends a session.
func (s *Server) Hangup(id string) error {
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		return ErrNotFound
	}
	sess.close("hang-up")
	return nil
}

func (s *Server) remove(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

// Session is one browser connection.
type Session struct {
	id, owner, remote string
	since             time.Time
	srv               *Server
	pc                *webrtc.PeerConnection
	log               *slog.Logger
	voice             *audio.VoiceSource
	tracks            [2]*webrtc.TrackLocalStaticSample
	tap               *audio.Tap

	mu    sync.Mutex
	state string
	mic   bool
	dc    *webrtc.DataChannel

	closeOnce sync.Once
	done      chan struct{}
}

func (x *Session) hasMic() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.mic
}

func (x *Session) info() SessionInfo {
	x.mu.Lock()
	defer x.mu.Unlock()
	in := SessionInfo{ID: x.id, Remote: x.remote, State: x.state, Since: x.since, Mic: x.mic}
	if a := x.srv.cfg.Arbiter; a != nil {
		in.Keyed = a.Holds(x.owner)
	}
	if x.tap != nil {
		in.Dropped = x.tap.Dropped()
	}
	return in
}

func (x *Session) setup(ctx context.Context, offerSDP string) error {
	pc := x.pc
	pc.OnTrack(x.onTrack)
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "ptt" {
			return
		}
		x.mu.Lock()
		x.dc = dc
		x.mu.Unlock()
		dc.OnMessage(func(m webrtc.DataChannelMessage) { x.onPTT(m.Data) })
		dc.OnClose(func() { x.unkey("data channel closed") })
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		x.mu.Lock()
		x.state = st.String()
		x.mu.Unlock()
		switch st {
		case webrtc.PeerConnectionStateDisconnected:
			// May recover, but the transmitter must not wait for it.
			x.unkey("connection lost")
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			x.close("connection " + st.String())
		}
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		return fmt.Errorf("rtc: bad offer: %w", err)
	}
	// The browser offers main and sub as its first two recvonly audio
	// transceivers; AddTrack binds our tracks to them in order.
	for i, name := range []string{"main", "sub"} {
		tr, err := webrtc.NewTrackLocalStaticSample(pcmu, name, "radio-ctl")
		if err != nil {
			return err
		}
		snd, err := pc.AddTrack(tr)
		if err != nil {
			return err
		}
		x.tracks[i] = tr
		go func() { // RTCP must be read for the sender to work
			buf := make([]byte, 1500)
			for {
				if _, _, err := snd.Read(buf); err != nil {
					return
				}
			}
		}()
	}
	for _, t := range pc.GetTransceivers() {
		if t.Direction() == webrtc.RTPTransceiverDirectionRecvonly || t.Direction() == webrtc.RTPTransceiverDirectionSendrecv {
			if t.Kind() == webrtc.RTPCodecTypeAudio && t.Sender() == nil {
				x.mic = true
			}
		}
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return fmt.Errorf("rtc: answer: %w", err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("rtc: ICE gathering timed out")
	}
	return nil
}

func (x *Session) start() {
	x.tap = x.srv.cfg.Hub.Subscribe("webrtc:"+x.id, 50, false)
	go x.downlink()
}

// downlink encodes the hub's bands into the two tracks, 20 ms per packet.
func (x *Session) downlink() {
	var dec [2]audio.Decimator
	mono := make([]int16, audio.PeriodFrames)
	var pcm [2][]int16
	for b := range x.tap.C() {
		for _, band := range audio.Bands {
			for i := range mono {
				if b.Open[band] {
					mono[i] = b.RX[i*audio.Channels+int(band)]
				} else {
					mono[i] = 0
				}
			}
			pcm[band] = dec[band].Process(mono, pcm[band])
			if len(pcm[band]) >= 160 { // 20 ms at 8 kHz
				pkt := make([]byte, 160)
				for i, s := range pcm[band][:160] {
					pkt[i] = audio.ULawEncode(s)
				}
				pcm[band] = append(pcm[band][:0], pcm[band][160:]...)
				// Errors only mean the peer is gone; close() follows.
				_ = x.tracks[band].WriteSample(media.Sample{Data: pkt, Duration: 20 * time.Millisecond})
			}
		}
	}
}

// onTrack decodes the microphone into the voice source.
func (x *Session) onTrack(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
	x.mu.Lock()
	x.mic = true
	x.mu.Unlock()
	if t.Codec().MimeType != webrtc.MimeTypePCMU {
		x.log.Warn("audio: unsupported uplink codec", "codec", t.Codec().MimeType)
		return
	}
	var up audio.Interpolator
	lin := make([]int16, 0, 320)
	out := make([]int16, 0, 320*audio.Ratio48to8)
	a := x.srv.cfg.Arbiter
	for {
		pkt, _, err := t.ReadRTP()
		if err != nil {
			return
		}
		// Only queue audio while this session is keyed: nothing stale may
		// reach the transmitter at the next key-up.
		if a == nil || !a.Holds(x.owner) {
			continue
		}
		lin = lin[:0]
		for _, u := range pkt.Payload {
			lin = append(lin, audio.ULawDecode(u))
		}
		out = up.Process(lin, out[:0])
		x.voice.Push(out)
	}
}

type pttMsg struct {
	PTT *bool `json:"ptt"`
	Seq int64 `json:"seq"`
}

type txReply struct {
	Type   string `json:"type"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Seq    int64  `json:"seq,omitempty"`
}

func (x *Session) reply(r txReply) {
	r.Type = "tx"
	b, _ := json.Marshal(r)
	x.mu.Lock()
	dc := x.dc
	x.mu.Unlock()
	if dc != nil {
		_ = dc.SendText(string(b))
	}
}

func (x *Session) onPTT(data []byte) {
	var m pttMsg
	if err := json.Unmarshal(data, &m); err != nil || m.PTT == nil {
		x.reply(txReply{State: "error", Reason: "expected {\"ptt\":true|false,\"seq\":n}"})
		return
	}
	a := x.srv.cfg.Arbiter
	if !*m.PTT {
		x.unkey("released")
		x.reply(txReply{State: "off", Seq: m.Seq})
		return
	}
	if a == nil {
		x.reply(txReply{State: "denied", Reason: "transmit is not available: the daemon has no TX audio device (--audio-playback)", Seq: m.Seq})
		return
	}
	if a.Heartbeat(x.owner) {
		return // still keyed; heartbeats are not acknowledged
	}
	if !x.hasMic() {
		x.reply(txReply{State: "denied", Reason: "no microphone in this session", Seq: m.Seq})
		return
	}
	x.voice.Reset()
	if err := a.Key(x.owner, txarb.Voice, x.voice); err != nil {
		var d *txarb.DeniedError
		reason := err.Error()
		if errors.As(err, &d) {
			reason = d.Reason
		}
		x.reply(txReply{State: "denied", Reason: reason, Seq: m.Seq})
		return
	}
	x.reply(txReply{State: "on", Seq: m.Seq})
}

func (x *Session) unkey(why string) {
	if a := x.srv.cfg.Arbiter; a != nil && a.Holds(x.owner) {
		x.log.Info("audio: unkey", "reason", why)
		_ = a.Unkey(x.owner)
	}
}

func (x *Session) close(why string) {
	x.closeOnce.Do(func() {
		x.unkey(why)
		if x.tap != nil {
			x.tap.Close()
		}
		x.srv.remove(x.id)
		go x.pc.Close() // Close may call back into OnConnectionStateChange
		close(x.done)
		x.log.Info("audio: session ended", "reason", why)
	})
}
