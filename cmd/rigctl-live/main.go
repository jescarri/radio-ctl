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
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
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
	rigConn, err := net.DialTimeout("tcp", *rigAddr, time.Duration(*timeout)*time.Millisecond)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rigctl-live: connect %s: %v (is the daemon running?)\n", *rigAddr, err)
		os.Exit(1)
	}
	rigReader := bufio.NewReaderSize(rigConn, 4096)
	defer rigConn.Close()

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
			_, msg, rerr := conn.ReadMessage()
			if rerr != nil {
				print("[ws]", "closed")
				return
			}
			print("[ws]", strings.TrimSpace(string(msg)))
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

		rigConn.SetReadDeadline(time.Now().Add(time.Duration(*timeout) * time.Millisecond))
		if _, werr := rigConn.Write([]byte(line + "\n")); werr != nil {
			fmt.Fprintf(os.Stderr, "rigctl-live: send: %v\n", werr)
			continue
		}
		// Read the response block: lines until a blank line (upstream framing).
		for {
			l, rerr := rigReader.ReadString('\n')
			if rerr != nil {
				print("[rig]", "<read error: "+rerr.Error()+">")
				break
			}
			l = strings.TrimRight(l, "\r\n")
			if l == "" {
				break // end of this response block
			}
			print("[rig]", l)
		}
	}

	// Let the WS goroutine wind down briefly before exiting.
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
	}
}

func printHelp() {
	fmt.Println(`Commands (sent over rigctld, upstream rigctl syntax):
  f / F <hz>            get_freq / set_freq
  m / M <mode> [pb]     get_mode / set_mode   (LSB USB CW FM)
  v / V [vfo]           get_vfo / set_vfo     (MAIN SUB A B)
  i / I <hz>            get_rit / set_rit
  x / X <hz> [mode]     get_xit / set_xit
  a / A <db>            get_att / set_att
  n / N <hz>            get_ctcss_tone / set_ctcss_tone
  d / D <code>          get_dcs_code / set_dcs_code
  j / J <n>             get_mem / set_mem
  t <0|1>              get_dcd   (read data-carrier detect)
  T <0|1>              set_ptt   (key PTT — gated by the daemon's policy)
  *                     reset

Console:
  help / ?              this help
  quit / exit           leave (Ctrl-D also works)

The live [ws] lines are pushed from the daemon's WebSocket stream — state
changes made here or by any other client appear in real time.`)
}
