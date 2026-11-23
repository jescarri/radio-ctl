// Command radio-ctl is the IC-910(H) control daemon. One CI-V link and one
// state engine serve two surfaces at once:
//
//   - a Hamlib-compatible rigctld on TCP (default :4532) for Gpredict, WSJT-X,
//     fldigi, CQRLOG, `rigctl -m 2`, …;
//   - an HTTP + WebSocket API with a browser console (default :8080).
//
// Safety: the transmitter can never be keyed unless --allow-transmit is given
// (PTT, CW and VOX-on are refused in the rig layer and again in the transport),
// and --read-only refuses every CI-V frame that is not a pure query.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/api"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/satdb"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tracker"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
	"gitlab.identitylabs.mx/ai/radio-ctl/web"
)

const version = "0.2.0"

func main() { os.Exit(run(os.Args[1:])) }

func configPath(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return name
	}
	return filepath.Join(dir, "radio-ctl", name)
}

// openStore opens the database. On first use it imports a legacy presets
// file when one exists, or loads the seed catalog.
func openStore(dbPath, presetsPath string, log *slog.Logger) (*store.Store, error) {
	st, fresh, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return st, nil
	}
	if _, err := os.Stat(presetsPath); err == nil {
		legacy, err := preset.Load(presetsPath)
		if err != nil {
			st.Close()
			return nil, err
		}
		if err := st.ImportPresets(legacy.List()); err != nil {
			st.Close()
			return nil, fmt.Errorf("importing %s: %w", presetsPath, err)
		}
		log.Info("imported legacy presets into the database", "from", presetsPath, "db", dbPath)
		return st, nil
	}
	if err := st.Seed(); err != nil {
		st.Close()
		return nil, err
	}
	log.Info("created database with the starter catalog", "db", dbPath)
	return st, nil
}

func run(args []string) int {
	fs := flag.NewFlagSet("radio-ctl", flag.ContinueOnError)
	var (
		device    = fs.String("device", "", "serial device of the radio, e.g. /dev/ttyUSB0")
		fake      = fs.Bool("fake-rig", false, "use the built-in IC-910 emulator instead of a radio")
		baud      = fs.Int("baud", 19200, "CI-V baud rate (300, 1200, 4800, 9600, 19200)")
		civAddr   = fs.String("civ-addr", "0x60", "radio CI-V address")
		rigAddr   = fs.String("rigctld-addr", ":4532", "rigctld listen address (empty disables)")
		apiAddr   = fs.String("api-addr", ":8080", "HTTP/WebSocket listen address (empty disables)")
		vfoMode   = fs.Bool("vfo", false, "rigctld VFO mode (like rigctld -o)")
		password  = fs.String("password", "", "require \\password (MD5 of this secret) on rigctld connections")
		readOnly  = fs.Bool("read-only", false, "refuse every CI-V frame that would change the radio")
		allowTX   = fs.Bool("allow-transmit", false, "allow PTT, CW and VOX (transmit is refused by default)")
		pttMode   = fs.String("ptt", "cat", "how to key: cat (CI-V 1C 00) or rts-dtr (hardware gate on DATA MAIN pin 3; needs --allow-transmit and --device)")
		quirk     = fs.Bool("mode-quirk", false, "IC-910 firmware with swapped FM/RTTY mode codes")
		dbPath    = fs.String("db", configPath("radio-ctl.db"), "SQLite database for satellites, repeaters, simplex channels and settings")
		presets   = fs.String("presets", configPath("presets.json"), "legacy presets JSON, imported once when the database is created")
		meterPoll = fs.Duration("meter-poll", time.Second, "S-meter/squelch poll interval for the event stream (0 disables)")
		satSync   = fs.Bool("sat-sync", true, "keep the SatNOGS satellite catalog and CelesTrak orbital elements up to date (network)")
		satnogs   = fs.String("satnogs-url", "https://db.satnogs.org", "SatNOGS DB base URL")
		celestrak = fs.String("celestrak-url", "https://celestrak.org", "CelesTrak base URL")
		trace     = fs.Bool("civ-trace", false, "log every CI-V frame")
		logLevel  = fs.String("log-level", "info", "debug, info, warn or error")
		showVer   = fs.Bool("version", false, "print the version and exit")
		tlsCert   = fs.String("tls-cert", "", "serve the API/console over HTTPS with this certificate (a reverse proxy is preferred)")
		tlsKey    = fs.String("tls-key", "", "private key for --tls-cert")
		origins   = fs.String("allowed-origins", "", "comma-separated extra Origins accepted for state-changing requests (same-origin is always accepted)")
		trustFwd  = fs.Bool("trust-forwarded-host", false, "compare Origin with X-Forwarded-Host (reverse proxy that rewrites Host)")
	)
	var af audioFlags
	af.register(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	// Go's flag parsing stops at the first non-flag word and ignores the
	// rest, so a typo like "audio-playback hw:X" (no dashes) would silently
	// drop every flag after it.
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "radio-ctl: unexpected argument %q (missing \"--\"?); everything after it was ignored\n", fs.Arg(0))
		return 2
	}
	if *showVer {
		fmt.Println("radio-ctl", version, "—", rigctld.HamlibVersion)
		return 0
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*logLevel)); err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl: bad --log-level:", err)
		return 2
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	addr, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(*civAddr), "0x"), 16, 8)
	if err != nil || addr == 0 {
		fmt.Fprintln(os.Stderr, "radio-ctl: bad --civ-addr (hex, e.g. 0x60)")
		return 2
	}
	if *readOnly && *allowTX {
		fmt.Fprintln(os.Stderr, "radio-ctl: --read-only and --allow-transmit are mutually exclusive")
		return 2
	}
	switch *pttMode {
	case "cat":
	case "rts-dtr":
		if !*allowTX || *device == "" || *fake {
			fmt.Fprintln(os.Stderr, "radio-ctl: --ptt rts-dtr needs --allow-transmit and a serial --device")
			return 2
		}
	default:
		fmt.Fprintln(os.Stderr, "radio-ctl: --ptt must be cat or rts-dtr")
		return 2
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		fmt.Fprintln(os.Stderr, "radio-ctl: --tls-cert and --tls-key go together")
		return 2
	}
	if err := af.validate(*fake); err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl:", err)
		return 2
	}

	guards := []transport.Guard{}
	if *readOnly {
		guards = append(guards, transport.ReadOnlyGuard)
	}
	if !*allowTX {
		guards = append(guards, transport.NoTransmitGuard)
	}
	linkCfg := transport.LinkConfig{Addr: byte(addr), Guard: transport.Chain(guards...)}
	if *trace {
		linkCfg.Trace = func(dir string, b []byte) { log.Info("civ", "dir", dir, "frame", fmt.Sprintf("% x", b)) }
	}

	var tr transport.Transport
	var keyer rig.PTTKeyer
	devName := *device
	switch {
	case *fake:
		f := transport.NewFakeRig()
		f.Addr = byte(addr)
		tr = transport.NewFakeLink(f, linkCfg)
		devName = "fake-rig"
	case *device != "":
		s := transport.NewSerial(*device, *baud, linkCfg)
		s.HardwarePTT = *pttMode == "rts-dtr"
		if s.HardwarePTT {
			keyer = s
		}
		if err := s.Open(); err != nil {
			fmt.Fprintf(os.Stderr, "radio-ctl: open %s: %v\n", *device, err)
			return 1
		}
		tr = s
	default:
		fmt.Fprintln(os.Stderr, "radio-ctl: --device is required unless --fake-rig is set")
		return 2
	}

	r, err := rig.New(rig.Config{Transport: tr, Addr: byte(addr), ModeQuirk: *quirk, AllowTransmit: *allowTX, PTTKeyer: keyer, Logger: log})
	if err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl:", err)
		return 1
	}
	defer r.Close()
	if err := r.Open(*readOnly); err != nil {
		fmt.Fprintf(os.Stderr, "radio-ctl: radio not answering on %s at %d baud (CI-V 0x%02x): %v\n", devName, *baud, addr, err)
		return 1
	}
	if err := r.Do(func(s *rig.Session) error { return s.Refresh() }); err != nil {
		log.Warn("initial read incomplete", "err", err)
	}
	log.Info("radio online", "device", devName, "baud", *baud, "civ", fmt.Sprintf("0x%02x", addr),
		"read_only", *readOnly, "transmit", *allowTX, "ptt", *pttMode)

	db, err := openStore(*dbPath, *presets, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl: database:", err)
		return 1
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 4)

	var rc *rigctld.Server
	if *rigAddr != "" {
		rc = rigctld.New(r, rigctld.Config{ListenAddr: *rigAddr, VFOMode: *vfoMode, Password: *password,
			Logger: log, OnHalt: stop, DevicePath: devName, Baud: *baud})
		ln, err := net.Listen("tcp", *rigAddr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "radio-ctl: rigctld:", err)
			return 1
		}
		go func() { errc <- rc.Serve(ln) }()
		log.Info("rigctld listening", "addr", ln.Addr().String(), "vfo_mode", *vfoMode)
	}

	sats, err := satdb.New(db, satdb.Config{SatnogsURL: *satnogs, CelestrakURL: *celestrak, Offline: !*satSync,
		UserAgent: "radio-ctl/" + version + " (amateur satellite tracking)"}, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl: satellite catalog:", err)
		return 1
	}
	go sats.Run(ctx, 5*time.Second)
	// With --read-only the tracker computes Doppler but never sends it.
	trk := tracker.New(tracker.Options{Rig: r, Store: db, Orbits: sats, Simulate: *readOnly, Log: log})
	trkStop := make(chan struct{})
	defer close(trkStop)
	go trk.Run(trkStop)

	aud, err := startAudio(ctx, af, r, tr, db, *dbPath, trk, log, errc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "radio-ctl: audio:", err)
		return 2
	}
	defer aud.close()

	var httpSrv *http.Server
	if *apiAddr != "" {
		opts := api.Options{Version: version, Device: devName, Baud: *baud, ReadOnly: *readOnly, UI: web.Handler(),
			Sats: sats, Tracker: trk, EnforceOrigin: *allowTX, TrustForwarded: *trustFwd}
		for _, o := range strings.Split(*origins, ",") {
			if o = strings.TrimSpace(o); o != "" {
				opts.AllowedOrigins = append(opts.AllowedOrigins, o)
			}
		}
		if aud != nil {
			opts.Audio, opts.RTC, opts.TNC = aud.hub, aud.rtc, aud.svc
			if aud.arb != nil {
				opts.TX = aud.arb
			}
		}
		srv := api.New(r, db, opts, log)
		httpSrv = &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
		ln, err := net.Listen("tcp", *apiAddr)
		if err != nil {
			fmt.Fprintln(os.Stderr, "radio-ctl: api:", err)
			return 1
		}
		scheme := "http"
		if *tlsCert != "" {
			scheme = "https"
		}
		go func() {
			var err error
			if *tlsCert != "" {
				err = httpSrv.ServeTLS(ln, *tlsCert, *tlsKey)
			} else {
				err = httpSrv.Serve(ln)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
		log.Info("web console and API listening", "addr", scheme+"://"+ln.Addr().String())
	}

	pollStop := make(chan struct{})
	r.StartMeterPolling(*meterPoll, pollStop)

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errc:
		if err != nil {
			log.Error("listener failed", "err", err)
		}
	}
	close(pollStop)
	if rc != nil {
		rc.Close()
	}
	if httpSrv != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(sctx)
	}
	return 0
}
