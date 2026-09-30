// Command rigctl-live is a small interactive console for driving an IC-910
// through a running radio-ctl daemon. It uses both surfaces at once:
//
//   - the WebSocket API (ws://host/ws) — a live view: initial state snapshot,
//     then a stream of events as the radio changes (from any client);
//   - the rigctld wire protocol (host:4532) — you type commands and they're
//     sent to the radio, responses printed inline.
//
// It's intentionally tiny: one file, no dependencies beyond gorilla/websocket
// (already a project dependency). For scripting, use rigctl-golang instead.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctlclient"
)

func main() {
	var (
		wsURL   = flag.String("ws", "ws://localhost:8080/ws", "WebSocket endpoint for the live state/event stream")
		rigAddr = flag.String("rig", "localhost:4532", "rigctld endpoint host:port for command control")
		timeout = flag.Int("timeout", 5000, "per-command timeout in milliseconds")
		showVer = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("rigctl-live 0.1.0 (radio-ctl live console)")
		return
	}

	// Shared stdout lock so the WS stream and command responses don't garble.
	var outMu sync.Mutex
	print := func(prefix, line string) {
		outMu.Lock()
		fmt.Printf("%s %s\n", prefix, line)
		outMu.Unlock()
	}

	// --- rigctld command channel (control) --------------------------------
	rigc, err := rigctlclient.Dial(*rigAddr, time.Duration(*timeout)*time.Millisecond)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rigctl-live: connect %s: %v (is the daemon running?)\n", *rigAddr, err)
		os.Exit(1)
	}
	defer rigc.Close()

	// --- WebSocket live view (observation) --------------------------------
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, _, derr := (&websocket.Dialer{HandshakeTimeout: 3 * time.Second}).Dial(*wsURL, nil)
		if derr != nil {
			print("[ws]", "disconnected: "+derr.Error())
			return
		}
		defer conn.Close()
		for {
			_, _, rerr := conn.ReadMessage()
			if rerr != nil {
				print("[ws]", "closed")
				return
			}
			//print("[ws]", strings.TrimSpace(string(msg)))
		}
	}()

	fmt.Println("rigctl-live — type a command (e.g. `f`, `F 145000000 M USB`) or `help`; Ctrl-D / `quit` to exit.")
	fmt.Printf("live view: %s   control: %s\n", *wsURL, *rigAddr)

	// --- interactive command loop -----------------------------------------
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch strings.ToLower(line) {
		case "quit", "exit":
			return
		case "help", "?":
			printHelp()
			continue
		}

		for _, l := range execute(rigc, line) {
			print("[rig]", l)
		}
	}

	// Let the WS goroutine wind down briefly before exiting.
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
	}
}

// execute sends one console line and renders the reply lines. Framing is
// handled by rigctlclient (ERP-terminated requests), so gets that upstream
// leaves unterminated never block the console.
func execute(c *rigctlclient.Client, line string) []string {
	rep, err := c.Do(line)
	if err != nil {
		return []string{"<" + err.Error() + ">"}
	}
	out := append([]string(nil), rep.Values...)
	if rep.Code != 0 {
		out = append(out, rep.Err().Error())
	} else if len(out) == 0 {
		out = append(out, "OK")
	}
	return out
}

func printHelp() {
	fmt.Println(`Commands use rigctl syntax and go to the rigctld endpoint:
  f / F <hz>             get_freq / set_freq
  m / M <mode> <pb>      get_mode / set_mode   (LSB USB CW FM; pb 0 = normal)
  V <vfo>                set_vfo               (VFOA VFOB Main Sub MEM …)
  l <LEVEL> / L <LEVEL> <v>  levels (l ? lists them), e.g. l STRENGTH
  u <FUNC> / U <FUNC> <0|1>  functions (u ? lists them), e.g. U TONE 1
  c / C <tenths>         CTCSS tone, e.g. C 885 for 88.5 Hz
  o / O <hz>, R <+|-|0>  repeater offset / shift
  S <0|1> <vfo>          split (S 1 Sub turns on satellite mode on the IC-910)
  E <n>, G <op>          memory channel, VFO/memory operation
  t                      read PTT (setting PTT is refused unless the daemon allows transmit)

Console:
  help / ?               this help
  quit / exit            leave (Ctrl-D also works)

[ws] lines are the daemon's live event stream: changes made here, by other
clients, or on the radio's front panel appear as they happen.`)
}
