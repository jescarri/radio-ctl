package tnc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/aprs"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/ax25"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tnc/agw"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// Config configures the Service.
type Config struct {
	Rig   *rig.Rig
	Hub   *audio.Hub
	Store *store.Store
	// Arbiter grants TNC transmissions; nil = receive only.
	Arbiter *txarb.Arbiter
	// Dir holds direwolf.conf and the TX FIFO (Direwolf's working directory).
	Dir    string
	Binary string // default "direwolf"
	// UDPPort is where the hub sends Direwolf its audio (default 7355).
	UDPPort  int
	AGWPort  int // default 8000
	KISSPort int // 0 = off (Direwolf binds it on every interface)
	// TXDevice selects Direwolf's output: "" = the FIFO (no kernel module
	// needed); otherwise Direwolf plays into TXPlay (e.g.
	// plughw:Loopback,0,0) and OpenTXCapture reads the other end.
	TXPlay        string
	OpenTXCapture func() (audio.Source, error)

	// TrackerActive reports a running satellite tracking session (the
	// tracker then owns the radio's frequencies).
	TrackerActive func() bool

	TrackTTL   time.Duration // default 24 h
	StationTTL time.Duration // default 7 days
	Log        *slog.Logger
}

// Settings persist in the store (settings key "tnc").
type Settings struct {
	Enabled bool                   `json:"enabled"`
	Profile string                 `json:"profile"`
	Freqs   map[string]Frequencies `json:"freqs,omitempty"` // per profile, operator-set
}

// SettingsKey is the store key.
const SettingsKey = "tnc"

// Status is the TNC's state for the API.
type Status struct {
	Available bool            `json:"available"` // audio hub present
	Enabled   bool            `json:"enabled"`
	State     string          `json:"state"`
	Message   string          `json:"message,omitempty"`
	PID       int             `json:"pid,omitempty"`
	Starts    int             `json:"starts"`
	Profile   string          `json:"profile"`
	Callsign  string          `json:"callsign,omitempty"`
	AGW       bool            `json:"agw"`
	Version   string          `json:"version,omitempty"`
	Ports     []string        `json:"ports,omitempty"`
	Levels    [2]ChannelLevel `json:"levels"`
	TXAudio   string          `json:"tx_audio"` // fifo | <ALSA device>
	TXBlocked string          `json:"tx_blocked,omitempty"`
	Heard     uint64          `json:"heard"`
	Sent      uint64          `json:"sent"`
	Profiles  []Profile       `json:"profiles"`
	// Frequencies of the selected profile; Radio lists what is wrong with
	// the radio for it (empty = ready).
	Frequencies Frequencies            `json:"frequencies"`
	AllFreqs    map[string]Frequencies `json:"profile_frequencies"`
	Radio       []string               `json:"radio,omitempty"`
}

// FrameInfo is one frame for the monitor.
type FrameInfo struct {
	ID      uint64       `json:"id"`
	T       time.Time    `json:"t"`
	Channel int          `json:"channel"`
	Dir     string       `json:"dir"` // rx | tx
	Kind    string       `json:"kind"`
	Text    string       `json:"text"` // TNC2 monitor line
	Packet  *aprs.Packet `json:"aprs,omitempty"`
	Error   string       `json:"error,omitempty"`
}

// Service is the TNC.
type Service struct {
	cfg  Config
	log  *slog.Logger
	sup  *supervisor
	loop *audio.LoopbackSource

	ctx context.Context

	mu       sync.Mutex
	settings Settings
	profile  Profile
	call     string
	client   *agw.Client
	version  string
	ports    []string
	levels   levelParser
	frames   []FrameInfo
	logLines []string
	runStop  context.CancelFunc

	frameID  atomic.Uint64
	cooldown atomic.Pointer[time.Time]
	heard    atomic.Uint64
	sent     atomic.Uint64

	msgs     *messenger
	sessions *sessions
}

const (
	maxFrames   = 2000
	maxLogLines = 300
)

// New builds the Service; Run starts it.
func New(cfg Config) *Service {
	if cfg.Binary == "" {
		cfg.Binary = "direwolf"
	}
	if cfg.UDPPort == 0 {
		cfg.UDPPort = 7355
	}
	if cfg.AGWPort == 0 {
		cfg.AGWPort = 8000
	}
	if cfg.TrackTTL <= 0 {
		cfg.TrackTTL = 24 * time.Hour
	}
	if cfg.StationTTL <= 0 {
		cfg.StationTTL = 7 * 24 * time.Hour
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	s := &Service{cfg: cfg, log: cfg.Log, settings: Settings{Profile: Profiles[0].Name}, profile: Profiles[0]}
	s.sup = &supervisor{log: cfg.Log, onState: s.onSupState, onLine: s.onLine, ready: s.connectAGW}
	open := cfg.OpenTXCapture
	if cfg.TXPlay == "" {
		fifo := filepath.Join(cfg.Dir, FIFOName)
		open = func() (audio.Source, error) { return openFIFO(fifo) }
	}
	s.loop = audio.NewLoopbackSource(open, cfg.Log)
	s.msgs = &messenger{svc: s}
	s.sessions = &sessions{svc: s, m: map[string]*Session{}}
	if cfg.Store != nil {
		var st Settings
		if v, err := cfg.Store.Settings(); err == nil {
			if raw, ok := v[SettingsKey]; ok {
				b, _ := json.Marshal(raw)
				if json.Unmarshal(b, &st) == nil {
					if p, ok := ProfileByName(st.Profile); ok {
						s.settings, s.profile = st, p
					} else {
						s.settings.Enabled, s.settings.Freqs = st.Enabled, st.Freqs
					}
				}
			}
		}
	}
	return s
}

// Run starts the background work and, when the TNC was on, Direwolf. It
// blocks until ctx is done, then stops Direwolf.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.loop.Activate(true)
	go s.loop.Run(ctx)
	go s.keyer(ctx)
	go s.msgs.run(ctx)
	go s.prune(ctx)
	s.mu.Lock()
	enabled := s.settings.Enabled
	s.mu.Unlock()
	if enabled {
		if err := s.Start(""); err != nil {
			s.log.Warn("tnc: not started", "err", err)
		}
	}
	<-ctx.Done()
	s.stopRun()
	s.sup.stop()
}

func (s *Service) prune(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if s.cfg.Store != nil {
			if err := s.cfg.Store.PruneAPRS(s.cfg.TrackTTL, s.cfg.StationTTL); err != nil {
				s.log.Warn("aprs: prune", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) callsign() string {
	if s.cfg.Store == nil {
		return ""
	}
	return s.cfg.Store.Callsign()
}

func (s *Service) saveSettings() {
	if s.cfg.Store == nil {
		return
	}
	s.mu.Lock()
	st := s.settings
	s.mu.Unlock()
	if _, err := s.cfg.Store.PutSettings(map[string]any{SettingsKey: map[string]any{"enabled": st.Enabled, "profile": st.Profile, "freqs": st.Freqs}}); err != nil {
		s.log.Warn("tnc: saving settings", "err", err)
	}
}

// ErrNoCallsign is returned when transmit features need the callsign.
var ErrNoCallsign = errors.New("tnc: set the station callsign first")

// Start (re)starts Direwolf with profile ("" = the current one).
func (s *Service) Start(profile string) error {
	if s.cfg.Hub == nil {
		return errors.New("tnc: audio is disabled (start radio-ctl with --audio-capture)")
	}
	s.mu.Lock()
	if s.ctx == nil {
		s.mu.Unlock()
		return errors.New("tnc: service not running")
	}
	p := s.profile
	if profile != "" {
		var ok bool
		if p, ok = ProfileByName(profile); !ok {
			s.mu.Unlock()
			return fmt.Errorf("tnc: unknown profile %q", profile)
		}
	}
	freqs := s.freqsLocked(p.Name)
	s.mu.Unlock()
	// The radio: satellite profiles belong to the tracker; terrestrial ones
	// cannot run while the tracker owns the frequencies, and are tuned now.
	tracking := s.cfg.TrackerActive != nil && s.cfg.TrackerActive()
	if !p.Satellite {
		if tracking {
			return errors.New("tnc: a satellite tracking session owns the radio: stop it, or use a satellite profile")
		}
		if err := s.tuneRadio(freqs); err != nil {
			return err
		}
	}
	call := s.callsign()
	txDev := fifoDevice
	if s.cfg.TXPlay != "" {
		txDev = s.cfg.TXPlay
	} else if err := makeFIFO(filepath.Join(s.cfg.Dir, FIFOName)); err != nil {
		return err
	}
	conf, err := Render(p, ConfParams{Callsign: call, UDPPort: s.cfg.UDPPort, TXDevice: txDev,
		AGWPort: s.cfg.AGWPort, KISSPort: s.cfg.KISSPort})
	if err != nil {
		return err
	}
	s.stopRun()
	s.sup.stop()

	s.mu.Lock()
	s.profile, s.call = p, call
	s.settings.Enabled, s.settings.Profile = true, p.Name
	s.levels = levelParser{}
	runCtx, cancel := context.WithCancel(s.ctx)
	s.runStop = cancel
	s.mu.Unlock()
	s.saveSettings()

	// Direwolf's receive audio: ungated stereo from the hub.
	fw := &audio.UDPForwarder{Addr: fmt.Sprintf("127.0.0.1:%d", s.cfg.UDPPort), Log: s.log}
	tap := s.cfg.Hub.Subscribe("direwolf", 50, false)
	go func() {
		if err := fw.Run(runCtx, tap); err != nil {
			s.log.Error("tnc: audio to direwolf", "err", err)
		}
	}()
	if call == "" {
		s.log.Warn("tnc: no station callsign: Direwolf runs receive-only (MYCALL N0CALL)")
	}
	s.log.Info("tnc: starting direwolf", "profile", p.Name, "dir", s.cfg.Dir, "agw", s.cfg.AGWPort, "udp", s.cfg.UDPPort)
	if s.cfg.KISSPort == 0 {
		s.log.Info("tnc: note: Direwolf 1.7 listens for AGW on every interface; firewall the port", "agw", s.cfg.AGWPort)
	}
	s.sup.start(procSpec{Binary: s.cfg.Binary, Dir: s.cfg.Dir, Conf: conf})
	s.publishState()
	return nil
}

// Ready reports whether Run has started.
func (s *Service) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx != nil
}

// Shutdown stops Direwolf without changing the saved settings (daemon exit).
func (s *Service) Shutdown() {
	s.stopRun()
	s.sup.stop()
}

// Stop stops Direwolf and remembers it is off.
func (s *Service) Stop() {
	s.stopRun()
	s.sup.stop()
	s.mu.Lock()
	s.settings.Enabled = false
	s.mu.Unlock()
	s.saveSettings()
	s.sessions.dropAll("TNC stopped")
	s.publishState()
}

func (s *Service) stopRun() {
	s.mu.Lock()
	cancel := s.runStop
	s.runStop = nil
	c := s.client
	s.client = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		c.Close()
	}
	if a := s.cfg.Arbiter; a != nil && a.Holds(txarb.OwnerTNC) {
		_ = a.Unkey(txarb.OwnerTNC)
	}
}

func (s *Service) onSupState(state, msg string) {
	if state != StateRunning {
		s.mu.Lock()
		s.client = nil
		s.mu.Unlock()
	}
	s.publishState()
}

func (s *Service) onLine(line string) {
	now := time.Now()
	s.mu.Lock()
	s.logLines = append(s.logLines, now.Format("15:04:05 ")+line)
	if len(s.logLines) > maxLogLines {
		s.logLines = s.logLines[len(s.logLines)-maxLogLines:]
	}
	s.levels.line(line, now)
	s.mu.Unlock()
	if isProblem(line) {
		s.log.Warn("direwolf: " + line)
	} else {
		s.log.Debug("direwolf: " + line)
	}
}

// connectAGW is the supervisor's readiness check: connect, register, and
// start monitoring.
func (s *Service) connectAGW(ctx context.Context) error {
	addr := fmt.Sprintf("127.0.0.1:%d", s.cfg.AGWPort)
	deadline := time.Now().Add(20 * time.Second)
	var c *agw.Client
	var err error
	for {
		dctx, cancel := context.WithTimeout(ctx, time.Second)
		c, err = agw.Dial(dctx, addr)
		cancel()
		if err == nil {
			break
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return fmt.Errorf("AGW port %s: %w", addr, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	maj, minor, err := c.Version(ctx)
	if err != nil {
		c.Close()
		return err
	}
	ports, err := c.Ports(ctx)
	if err != nil {
		c.Close()
		return err
	}
	s.mu.Lock()
	call := s.call
	s.mu.Unlock()
	if call != "" {
		if err := c.Register(ctx, call); err != nil {
			c.Close()
			return err
		}
	}
	if err := c.MonitorRaw(); err != nil {
		c.Close()
		return err
	}
	s.mu.Lock()
	s.client, s.version, s.ports = c, fmt.Sprintf("%d.%d", maj, minor), ports
	s.mu.Unlock()
	s.log.Info("tnc: direwolf ready", "agw_version", s.version, "ports", len(ports), "callsign", call)
	go s.events(c)
	return nil
}

func (s *Service) agwClient() (*agw.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, errNotRunning
	}
	return s.client, nil
}

func (s *Service) events(c *agw.Client) {
	for f := range c.Events() {
		switch f.Kind {
		case 'K':
			if len(f.Data) < 2 {
				continue
			}
			fr, err := ax25.Decode(f.Data[1:])
			if err != nil {
				s.addFrame(FrameInfo{T: time.Now(), Channel: f.Port, Dir: "rx", Kind: "?", Error: err.Error(),
					Text: fmt.Sprintf("% x", f.Data[1:])})
				continue
			}
			s.handleFrame(f.Port, fr)
		case 'C', 'D', 'd':
			s.sessions.event(f)
		}
	}
}

func (s *Service) channelEnabled(ch int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ch >= 0 && ch < 2 && s.profile.Channels[ch].Enabled
}

func (s *Service) addFrame(fi FrameInfo) FrameInfo {
	fi.ID = s.frameID.Add(1)
	s.mu.Lock()
	s.frames = append(s.frames, fi)
	if len(s.frames) > maxFrames {
		s.frames = s.frames[len(s.frames)-maxFrames:]
	}
	s.mu.Unlock()
	s.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTNCFrame, Data: fi})
	return fi
}

// handleFrame processes one received frame.
func (s *Service) handleFrame(ch int, fr *ax25.Frame) {
	if !s.channelEnabled(ch) {
		return
	}
	s.heard.Add(1)
	now := time.Now()
	fi := FrameInfo{T: now, Channel: ch, Dir: "rx", Kind: string(fr.Kind()), Text: fr.String()}
	var p *aprs.Packet
	if fr.IsUI() && fr.PID == ax25.PIDNoL3 {
		p = aprs.ParseFrame(fr)
		fi.Packet = p
	}
	s.addFrame(fi)
	if p == nil {
		return
	}
	s.recordStation(ch, fr, p, now)
	s.msgs.received(ch, p, now)
}

func (s *Service) recordStation(ch int, fr *ax25.Frame, p *aprs.Packet, now time.Time) {
	if s.cfg.Store == nil {
		return
	}
	src := p
	if p.ThirdParty != nil {
		src = p.ThirdParty
	}
	if src.Type == aprs.TypeMessage || src.Type == aprs.TypeOther && src.Position == nil {
		// Messages and unknown formats still count as "heard" for the sender.
		if p.ThirdParty != nil {
			return
		}
	}
	via := ""
	for i := len(fr.Path) - 1; i >= 0; i-- {
		if fr.Path[i].H {
			via = fr.Path[i].String()
			break
		}
	}
	h := store.APRSHeard{Call: strings.ToUpper(src.Reporter()), T: now, Channel: ch, Via: via,
		Path: strings.Join(p.Path, ","), Type: src.Type, Raw: p.Raw, Killed: src.Killed}
	if src.ObjectName != "" {
		h.Owner = src.Src
	}
	if src.Position != nil {
		lat, lon := src.Position.Lat, src.Position.Lon
		h.Lat, h.Lon = &lat, &lon
		h.Course, h.SpeedKmh, h.AltitudeM = src.CourseDeg, src.SpeedKmh, src.AltitudeM
	}
	if src.SymbolCode != "" {
		h.Symbol = src.SymbolTable + src.SymbolCode
	}
	if src.Type != aprs.TypeMessage && src.Type != aprs.TypeTelemetry && (src.Comment != "" || src.Position != nil) {
		c := src.Comment
		if src.Type == aprs.TypeMicE && src.MicEStatus != "" && c == "" {
			c = src.MicEStatus
		}
		h.Comment = &c
	}
	if src.Type == aprs.TypeStatus {
		st := src.Status
		h.Status = &st
	}
	if src.Weather != nil {
		h.Weather = src.Weather
	}
	st, err := s.cfg.Store.RecordAPRS(h)
	if err != nil {
		s.log.Warn("aprs: station db", "err", err)
		return
	}
	s.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventAPRSStation, Name: st.Call, Data: st})
}

// --- transmit --------------------------------------------------------------------------

// TXBlocked says why the TNC cannot transmit now ("" = it can).
func (s *Service) TXBlocked() string {
	if _, err := s.agwClient(); err != nil {
		return "the TNC is not running"
	}
	if s.callsign() == "" {
		return "no station callsign"
	}
	s.mu.Lock()
	call := s.call
	s.mu.Unlock()
	if call == "" {
		return "the callsign was set after the TNC started: restart the TNC"
	}
	if s.cfg.Arbiter == nil {
		return "no TX audio device (--audio-playback)"
	}
	return s.cfg.Arbiter.Blocked(txarb.TNC)
}

// SendUI transmits an APRS (UI) frame from the station on channel 0.
func (s *Service) SendUI(info string, path []string) (FrameInfo, error) {
	if why := s.TXBlocked(); why != "" {
		return FrameInfo{}, fmt.Errorf("tnc: cannot transmit: %s", why)
	}
	c, err := s.agwClient()
	if err != nil {
		return FrameInfo{}, err
	}
	s.mu.Lock()
	call := s.call
	if path == nil {
		path = s.profile.Path
	}
	s.mu.Unlock()
	line := call + ">" + aprs.ToCall
	for _, d := range path {
		line += "," + d
	}
	fr, err := ax25.ParseTNC2(line + ":" + info)
	if err != nil {
		return FrameInfo{}, err
	}
	raw, err := fr.Encode()
	if err != nil {
		return FrameInfo{}, err
	}
	if err := c.SendRaw(0, raw); err != nil {
		return FrameInfo{}, err
	}
	s.sent.Add(1)
	return s.addFrame(FrameInfo{T: time.Now(), Channel: 0, Dir: "tx", Kind: string(ax25.KindUI), Text: fr.String(), Packet: aprs.ParseFrame(fr)}), nil
}

// Beacon sends the station position (from the Tracking page's station).
func (s *Service) Beacon(comment string, symbol string) (FrameInfo, error) {
	if s.cfg.Store == nil {
		return FrameInfo{}, errors.New("tnc: no store")
	}
	st, err := s.cfg.Store.Station()
	if err != nil {
		return FrameInfo{}, err
	}
	if len(symbol) != 2 {
		symbol = "/-" // house
	}
	info, err := aprs.PositionInfo(st.Lat, st.Lon, symbol[0], symbol[1], true, comment)
	if err != nil {
		return FrameInfo{}, err
	}
	return s.SendUI(info, nil)
}

// keyer is how the TNC transmits (ADR-0001 §3, radio-ctl is the only TX
// authority). Direwolf has no PTT of its own: it writes each transmission
// into the TX FIFO as a burst (TXDELAY flags first). When audio appears the
// keyer asks the arbiter for the TNC lease (PTT on, then the gate opens and
// the queued audio plays from its first sample); when the queue is empty it
// asks the arbiter to unkey once the audio has played out. A refused key
// drops the audio, so nothing is ever sent late.
func (s *Service) keyer(ctx context.Context) {
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	releasing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pending := s.loop.Pending()
		a := s.cfg.Arbiter
		held := a != nil && a.Holds(txarb.OwnerTNC)
		switch {
		case pending > 0 && (!held || releasing):
			if until := s.cooldown.Load(); until != nil && time.Now().Before(*until) {
				s.loop.Discard()
				continue
			}
			if a == nil {
				s.refused("no TX audio device (--audio-playback)")
				continue
			}
			if err := a.Key(txarb.OwnerTNC, txarb.TNC, s.loop); err != nil {
				var d *txarb.DeniedError
				why := err.Error()
				if errors.As(err, &d) {
					why = d.Reason
				}
				s.refused(why)
				continue
			}
			releasing = false
		case pending == 0 && held && !releasing:
			a.ReleaseWhenDrained(txarb.OwnerTNC)
			releasing = true
		case !held:
			releasing = false
		}
	}
}

// refused drops a transmission the arbiter would not key.
func (s *Service) refused(why string) {
	s.loop.Discard()
	s.log.Warn("tnc: transmission dropped", "reason", why)
	s.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTNCState, Text: "transmission dropped: " + why, Data: s.Status()})
}

// OnRelease must be wired as the arbiter's OnRelease. After a forced end
// (time-out timer, operator switch) the rest of the transmission is dropped
// and the TNC may not key again for a few seconds.
func (s *Service) OnRelease(owner string, _ txarb.Kind, reason string) {
	if owner != txarb.OwnerTNC || reason == "released" {
		return
	}
	until := time.Now().Add(5 * time.Second)
	s.cooldown.Store(&until)
	s.loop.Discard()
}

// --- status ------------------------------------------------------------------------------

// Status reports the TNC.
func (s *Service) Status() Status {
	state, msg, pid, starts := s.sup.status()
	s.mu.Lock()
	st := Status{Available: s.cfg.Hub != nil, Enabled: s.settings.Enabled, State: state, Message: msg, PID: pid, Starts: starts,
		Profile: s.profile.Name, Callsign: s.call, AGW: s.client != nil, Version: s.version, Ports: s.ports, Levels: s.levels.levels,
		Heard: s.heard.Load(), Sent: s.sent.Load(), Profiles: Profiles, TXAudio: "fifo"}
	s.mu.Unlock()
	if s.cfg.TXPlay != "" {
		st.TXAudio = s.cfg.TXPlay
	}
	if e := s.loop.Err(); e != "" {
		st.Message = strings.TrimSpace(st.Message + " TX audio: " + e)
	}
	st.TXBlocked = s.TXBlocked()
	s.mu.Lock()
	st.Frequencies = s.freqsLocked(s.profile.Name)
	st.AllFreqs = map[string]Frequencies{}
	for _, p := range Profiles {
		st.AllFreqs[p.Name] = s.freqsLocked(p.Name)
	}
	s.mu.Unlock()
	if state != StateStopped {
		st.Radio = s.RadioCheck()
	}
	return st
}

func (s *Service) publishState() {
	s.cfg.Rig.Bus().Publish(rig.Event{Kind: rig.EventTNCState, Data: s.Status()})
}

// Frames returns up to limit monitor frames after id since (oldest first).
func (s *Service) Frames(since uint64, limit int) []FrameInfo {
	if limit <= 0 || limit > maxFrames {
		limit = maxFrames
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []FrameInfo{}
	for _, f := range s.frames {
		if f.ID > since {
			out = append(out, f)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Log returns Direwolf's recent output.
func (s *Service) Log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.logLines...)
}
