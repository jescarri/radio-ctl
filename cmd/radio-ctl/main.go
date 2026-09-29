// Command radio-ctl is the IC-910(H) control daemon. It wires a single CI-V
// writer to one authoritative state engine and exposes it on two surfaces that
// share that engine:
//
//   - the rigctld wire protocol (Hamlib parity) over TCP, default :4532 — for
//     Gpredict, fldigi, QtDxAtlas, and any other rigctld/rigctl client;
//   - an HTTP + WebSocket control plane (REST state + live event stream),
//     default :8080 — for a Web UI.
//
// Run it against the real radio with --device, or against the built-in IC-910
// emulator with --fake-rig (no hardware needed). See docs/USAGE.md.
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
	"syscall"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/api"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		device      = flag.String("device", "", "serial device path, e.g. /dev/ttyUSB0 (ignored with --fake-rig)")
		fakeRig     = flag.Bool("fake-rig", false, "use the built-in IC-910 FakeRig emulator instead of a real radio")
		baud        = flag.Int("baud", 19200, "serial baud rate (IC-910 default 19200)")
		rigctldAddr = flag.String("rigctld-addr", ":4532", "rigctld TCP listen address (host:port)")
		apiAddr     = flag.String("api-addr", ":8080", "HTTP/WS control-plane listen address (host:port)")
		legacy      = flag.Bool("legacy-responses", false, "rigctld: emit Hamlib 4.x OK/ERR instead of modern RPRT")
		meterPoll   = flag.Duration("meter-poll", 0, "background meter poll interval, e.g. 1s (0 disables polling)")
		blockPTT    = flag.Bool("block-ptt", false, "refuse live PTT keying (safety gate)")
		showVer     = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("radio-ctl 0.1.0 (IC-910 control daemon)")
		return 0
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// --- Transport: real serial or the FakeRig emulator -------------------
	var t transport.Transport
	if *fakeRig {
		t = transport.NewFakeRig()
		log.Info("transport", "mode", "fake-rig")
	} else {
		if *device == "" {
			fmt.Fprintln(os.Stderr, "radio-ctl: --device is required unless --fake-rig is set (see docs/USAGE.md)")
			return 2
		}
		s := transport.NewSerial(*device)
		if err := s.Open(); err != nil {
			fmt.Fprintf(os.Stderr, "radio-ctl: open %s: %v\n", *device, err)
			return 1
		}
		t = transport.NewWriter(s)
		log.Info("transport", "mode", "serial", "device", *device, "baud", *baud)
	}

	// --- Authoritative state engine --------------------------------------
	pttPolicy := rig.PTTAllow
	if *blockPTT {
		pttPolicy = rig.StaticPTTPolicy{Allow: false, Reason: "live PTT keying is disabled by --block-ptt"}
	}
	r, err := rig.New(rig.Config{Transport: t, PTTPolicy: pttPolicy, EnableEvents: true})
	if err != nil {
		fmt.Fprintf(os.Stderr, "radio-ctl: init rig: %v\n", err)
		return 1
	}
	defer func() { _ = r.Close() }()

	// --- Surface 1: rigctld wire protocol (TCP) --------------------------
	rc := rigctld.New(r, r, rigctld.Config{
		ListenAddr:      *rigctldAddr,
		LegacyResponses: *legacy,
	})
	rigctldErr := make(chan error, 1)
	go func() {
		log.Info("rigctld listening", "addr", *rigctldAddr)
		if err := rc.Listen(); err != nil && !errors.Is(err, net.ErrClosed) {
			rigctldErr <- err
		}
	}()

	// --- Surface 2: HTTP + WebSocket control plane -----------------------
	apiSrv := api.New(r, r.Bus(), log)
	httpLn, err := net.Listen("tcp", *apiAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "radio-ctl: listen %s: %v\n", *apiAddr, err)
		return 1
	}
	httpSrv := &http.Server{Handler: apiSrv.Handler(), ReadHeaderTimeout: 5 * time.Second}
	apiErr := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", *apiAddr)
		if err := httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			apiErr <- err
		}
	}()

	// --- Optional background meter poller (T14/D7,D9) --------------------
	var stopPoll func()
	if *meterPoll > 0 {
		apiSrv.StartMeterPolling(*meterPoll)
		stopPoll = apiSrv.StopMeterPolling
		log.Info("meter polling", "interval", meterPoll.String())
	}

	// --- Run until a surface fails or we get a termination signal --------
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case s := <-sig:
		log.Info("shutting down", "signal", s.String())
	case e := <-rigctldErr:
		fmt.Fprintf(os.Stderr, "radio-ctl: rigctld stopped: %v\n", e)
	case e := <-apiErr:
		fmt.Fprintf(os.Stderr, "radio-ctl: api stopped: %v\n", e)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	if stopPoll != nil {
		stopPoll()
	}
	_ = rc.Close()
	return 0
}
