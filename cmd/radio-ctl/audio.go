package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rtc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tnc"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tracker"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// audioFlags are the ADR-0002 audio hub options (and the ADR-0001 TNC
// plumbing that hangs off the hub).
type audioFlags struct {
	capture, playback, backend  string
	squelch                     string
	squelchInvert               bool
	invertMain, invertSub       bool
	ftdiLatency                 int
	softDBFS                    float64
	tncDir, direwolfBin         string
	tncUDPPort, tncAGW, tncKISS int
	tncTXDevice                 string
	tncTXPlay                   string
	webrtcUDP, webrtcPublicIP   string
	voiceTOT, dataTOT           time.Duration
}

func (a *audioFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&a.capture, "audio-capture", "", `receive device: L = MAIN, R = SUB (e.g. hw:CARD=CODEC; "fake" = synthetic receivers; empty disables audio)`)
	fs.StringVar(&a.playback, "audio-playback", "", `TX device, Line-Out L → DATA IN (e.g. hw:CARD=CODEC; "fake" discards; empty = receive-only)`)
	fs.StringVar(&a.backend, "audio-backend", "alsa", "alsa (pure-Go ioctls, hw: devices) or exec (arecord/aplay, any ALSA name)")
	fs.StringVar(&a.squelch, "squelch", audio.SquelchSoftware, "per-band squelch source for the browser gate: software (hiss detector, FM only), hardware (the radio's DATA pin 6 SQL lines via the CI-V cable's FTDI: CTS=MAIN, DSR=SUB; alias ftdi) or off")
	fs.BoolVar(&a.squelchInvert, "squelch-invert", false, "hardware squelch: invert the polarity of both lines")
	fs.BoolVar(&a.invertMain, "squelch-invert-main", false, "hardware squelch: invert the MAIN (CTS) line only")
	fs.BoolVar(&a.invertSub, "squelch-invert-sub", false, "hardware squelch: invert the SUB (DSR) line only")
	fs.IntVar(&a.ftdiLatency, "ftdi-latency", 0, "hardware squelch: set the CI-V cable's FTDI latency timer to this many ms (1 = snappiest gate; 0 leaves it; needs write access to sysfs)")
	fs.Float64Var(&a.softDBFS, "sw-squelch-dbfs", -45, "software squelch: 2.5–3.5 kHz hiss level (dBFS) above which a band is closed")
	fs.StringVar(&a.tncDir, "tnc-dir", "", "Direwolf's working directory: direwolf.conf and the TX FIFO (default: tnc/ next to --db)")
	fs.StringVar(&a.direwolfBin, "direwolf", "direwolf", "Direwolf binary (≥ 1.7)")
	fs.IntVar(&a.tncUDPPort, "tnc-udp-port", 7355, "loopback UDP port carrying the receive audio to Direwolf")
	fs.IntVar(&a.tncAGW, "tnc-agw-port", 8000, "Direwolf AGW port (radio-ctl is its client; Direwolf 1.7 binds every interface: firewall it)")
	fs.IntVar(&a.tncKISS, "tnc-kiss-port", 0, "Direwolf KISS TCP port for external apps (0 = off; binds every interface)")
	fs.StringVar(&a.tncTXDevice, "tnc-tx-device", "", "use the ALSA loopback instead of the FIFO: capture side Direwolf plays into (e.g. hw:Loopback,1,0; needs snd-aloop)")
	fs.StringVar(&a.tncTXPlay, "tnc-tx-play", "plughw:Loopback,0,0", "with --tnc-tx-device: the device Direwolf plays into")
	fs.StringVar(&a.webrtcUDP, "webrtc-udp", ":8443", "single UDP port for browser audio (WebRTC ICE); empty disables browser audio")
	fs.StringVar(&a.webrtcPublicIP, "webrtc-public-ip", "", "comma-separated addresses to advertise instead of the host's (NAT/containers)")
	fs.DurationVar(&a.voiceTOT, "voice-tot", 180*time.Second, "voice transmit time-out timer")
	fs.DurationVar(&a.dataTOT, "data-tot", 30*time.Second, "TNC transmit time-out timer")
}

// validate normalises the squelch source and checks the flags that can be
// judged before anything is opened. fakeRig: no serial port, so no FTDI lines.
func (a *audioFlags) validate(fakeRig bool) error {
	sq, err := audio.ParseSquelch(a.squelch)
	if err != nil {
		return fmt.Errorf("--squelch: %w", err)
	}
	a.squelch = sq
	if sq == audio.SquelchFTDI && fakeRig && a.capture != "" {
		return errors.New("--squelch hardware reads the CI-V cable's FTDI lines; it needs --device, not --fake-rig")
	}
	if a.ftdiLatency < 0 || a.ftdiLatency > 255 {
		return errors.New("--ftdi-latency must be 0 (leave) or 1..255 ms")
	}
	return nil
}

// audioStack is everything the audio flags built.
type audioStack struct {
	hub *audio.Hub
	arb *txarb.Arbiter
	rtc *rtc.Server
	svc *tnc.Service
}

func (s *audioStack) close() {
	if s == nil {
		return
	}
	if s.svc != nil {
		s.svc.Shutdown()
	}
	if s.rtc != nil {
		s.rtc.Close()
	}
	if s.arb != nil {
		s.arb.Close() // unkeys before the rig closes
	}
}

func openers(backend, dev string) (func() (audio.Source, error), func() (audio.Sink, error), error) {
	switch backend {
	case "alsa":
		return func() (audio.Source, error) { return audio.OpenALSACapture(dev) },
			func() (audio.Sink, error) { return audio.OpenALSAPlayback(dev) }, nil
	case "exec":
		return func() (audio.Source, error) { return audio.OpenExecCapture(dev) },
			func() (audio.Sink, error) { return audio.OpenExecPlayback(dev) }, nil
	}
	return nil, nil, fmt.Errorf("--audio-backend must be alsa or exec")
}

// startAudio builds the hub, the arbiter, WebRTC and the TNC plumbing. It
// returns nil when audio is disabled.
func startAudio(ctx context.Context, f audioFlags, r *rig.Rig, tr transport.Transport, db *store.Store, dbPath string,
	trk *tracker.Tracker, log *slog.Logger, errc chan<- error) (*audioStack, error) {
	if f.capture == "" {
		if f.playback != "" || f.tncTXDevice != "" {
			return nil, errors.New("--audio-playback and --tnc-tx-device need --audio-capture")
		}
		return nil, nil
	}
	if _, ok := tr.(transport.ModemReader); f.squelch == audio.SquelchFTDI && !ok {
		return nil, errors.New("--squelch hardware needs a serial --device (the FTDI CI-V cable)")
	}

	cfg := audio.Config{
		CaptureName: f.capture, PlaybackName: f.playback, Backend: f.backend,
		Squelch: f.squelch, SoftSquelch: audio.SoftSquelchConfig{ThresholdDBFS: f.softDBFS}, Log: log,
		Radio: func() audio.RadioContext {
			snap := r.Snapshot()
			st := trk.Status().State
			return audio.RadioContext{
				SatMode: snap.SatMode || st == tracker.StateWaiting || st == tracker.StateTracking,
				Mode:    [2]string{snap.Bands["Main"].Mode, snap.Bands["Sub"].Mode},
			}
		},
		OnSquelch: func(b audio.Band, open bool, source string) {
			r.Bus().Publish(rig.Event{Kind: rig.EventBandSquelch, VFO: b.VFO(), On: &open, Source: source})
		},
	}
	if f.capture == "fake" {
		cfg.Backend = "fake"
		cfg.OpenCapture = func() (audio.Source, error) { return &audio.FakeSource{}, nil }
	} else {
		capture, _, err := openers(f.backend, f.capture)
		if err != nil {
			return nil, err
		}
		cfg.OpenCapture = capture
	}
	switch f.playback {
	case "":
	case "fake":
		cfg.OpenPlayback = func() (audio.Sink, error) { return &audio.NullSink{}, nil }
	default:
		_, playback, err := openers(f.backend, f.playback)
		if err != nil {
			return nil, err
		}
		cfg.OpenPlayback = playback
	}
	st := &audioStack{hub: audio.New(cfg)}
	go st.hub.Run(ctx)

	if f.squelch == audio.SquelchFTDI {
		mr := tr.(transport.ModemReader)
		if f.ftdiLatency != 0 {
			if s, ok := tr.(*transport.Serial); ok {
				if err := transport.SetLatencyTimer(s.Path, f.ftdiLatency); err != nil {
					log.Warn("squelch: FTDI latency timer unchanged", "err", err)
				} else {
					log.Info("squelch: FTDI latency timer set", "ms", f.ftdiLatency)
				}
			}
		}
		lines := transport.SquelchLines{
			InvertMain: f.squelchInvert != f.invertMain,
			InvertSub:  f.squelchInvert != f.invertSub,
		}
		go func() {
			first := true
			for ctx.Err() == nil {
				err := transport.WatchSquelch(ctx, mr, lines, func(m, s bool, bits int) {
					st.hub.SetSquelch(audio.Main, m)
					st.hub.SetSquelch(audio.Sub, s)
					// The raw line states are what the bench check (hardware
					// doc §8) compares against the meter.
					cts, dsr := lines.Lines(bits)
					lvl := slog.LevelDebug
					if first {
						lvl, first = slog.LevelInfo, false
					}
					log.Log(ctx, lvl, "squelch: FTDI lines", "main_open", m, "sub_open", s, "cts", cts, "dsr", dsr)
				})
				if err != nil && ctx.Err() == nil {
					log.Warn("squelch: FTDI lines unreadable, retrying", "err", err)
					time.Sleep(time.Second)
				}
			}
		}()
	}

	// The arbiter exists whenever there is a TX audio path; without
	// --allow-transmit it simply refuses every lease.
	var svc *tnc.Service // set below, before anything can key
	if p := st.hub.Player(); p != nil {
		st.arb = txarb.New(txarb.Config{Rig: r, Player: p, Callsign: db.Callsign,
			VoiceTOT: f.voiceTOT, DataTOT: f.dataTOT, Log: log,
			OnRelease: func(owner string, k txarb.Kind, reason string) {
				if svc != nil {
					svc.OnRelease(owner, k, reason)
				}
			}})
	}

	// The TNC (ADR-0001): Direwolf supervised by radio-ctl.
	dir := f.tncDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(dbPath), "tnc")
	}
	tcfg := tnc.Config{Rig: r, Hub: st.hub, Store: db, Arbiter: st.arb, Dir: dir, Binary: f.direwolfBin,
		UDPPort: f.tncUDPPort, AGWPort: f.tncAGW, KISSPort: f.tncKISS,
		TrackerActive: func() bool {
			st := trk.Status().State
			return st == tracker.StateWaiting || st == tracker.StateTracking || st == tracker.StatePaused
		},
		Log: log.With("tnc", "direwolf")}
	if f.tncTXDevice != "" {
		capture, _, err := openers(f.backend, f.tncTXDevice)
		if err != nil {
			st.close()
			return nil, err
		}
		tcfg.TXPlay, tcfg.OpenTXCapture = f.tncTXPlay, capture
	}
	svc = tnc.New(tcfg)
	st.svc = svc
	go svc.Run(ctx)

	if f.webrtcUDP != "" {
		var ips []string
		for _, ip := range strings.Split(f.webrtcPublicIP, ",") {
			if ip = strings.TrimSpace(ip); ip != "" {
				ips = append(ips, ip)
			}
		}
		srv, err := rtc.NewServer(rtc.Config{UDP: f.webrtcUDP, PublicIPs: ips, Hub: st.hub, Arbiter: st.arb, Log: log})
		if err != nil {
			st.close()
			return nil, err
		}
		st.rtc = srv
		log.Info("browser audio (WebRTC) ready", "udp", f.webrtcUDP)
	}

	return st, nil
}
