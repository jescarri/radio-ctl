// Package rigctlclient is a rigctld protocol client with reliable framing.
//
// Upstream rigctld does not terminate successful get-commands (they print only
// their values), so a client cannot find the end of a plain response without
// knowing each command's output shape. This client sends every command with
// the Extended Response Protocol prefix '+', which upstream always ends with an
// `RPRT <code>` line, and strips the ERP header and record keys so callers get
// the same plain values rigctl prints.
package rigctlclient

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
)

// Client is one rigctld connection. Not safe for concurrent use.
type Client struct {
	conn    net.Conn
	r       *bufio.Reader
	timeout time.Duration
	// VFOMode must match the daemon's -o setting: commands then carry a VFO
	// token after the command.
	VFOMode bool
}

// Dial connects to host:port.
func Dial(addr string, timeout time.Duration) (*Client, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	return &Client{conn: c, r: bufio.NewReaderSize(c, 8192), timeout: timeout}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Reply is the outcome of one command.
type Reply struct {
	Command string   // long command name
	Values  []string // output values, keys stripped
	Code    int      // 0 or a negative Hamlib error code
}

// Err returns a Go error for a failed reply.
func (r Reply) Err() error {
	if r.Code == 0 {
		return nil
	}
	return fmt.Errorf("%s: error = %s", r.Command, rigctld.ErrorString(r.Code))
}

// ErrUnknown is returned for tokens rigctld does not know (it would stay
// silent, so the command is not sent).
var ErrUnknown = errors.New("unknown command")

var rprt = regexp.MustCompile(`^(.*)RPRT (-?[0-9]+)$`)

// Do sends one command line — a command token followed by its arguments, as
// typed for rigctl — and returns its values.
func (c *Client) Do(line string) (Reply, error) {
	line = strings.TrimSpace(line)
	tok, rest, _ := strings.Cut(line, " ")
	info, ok := rigctld.Lookup(tok)
	if !ok {
		return Reply{}, fmt.Errorf("%q: %w", tok, ErrUnknown)
	}
	name := "\\" + info.Name
	if info.Cmd >= 0x20 && info.Cmd < 0x7f {
		name = string(info.Cmd)
	}
	c.conn.SetDeadline(time.Now().Add(c.timeout))
	defer c.conn.SetDeadline(time.Time{})

	if info.Name == "chk_vfo" { // never ERP-terminated upstream
		if _, err := fmt.Fprintf(c.conn, "\\chk_vfo\n"); err != nil {
			return Reply{}, err
		}
		l, err := c.r.ReadString('\n')
		if err != nil {
			return Reply{}, err
		}
		return Reply{Command: info.Name, Values: []string{strings.TrimSpace(l)}}, nil
	}
	if _, err := fmt.Fprintf(c.conn, "+%s %s\n", name, rest); err != nil {
		return Reply{}, err
	}
	if info.Name == "halt" {
		return Reply{Command: info.Name}, nil
	}

	keys := map[string]bool{}
	for _, a := range info.Args {
		keys[a] = true
	}
	rep := Reply{Command: info.Name}
	header := true
	for {
		l, err := c.r.ReadString('\n')
		if err != nil {
			return rep, err
		}
		l = strings.TrimRight(l, "\r\n")
		if header {
			header = false
			if strings.HasPrefix(l, info.Name+":") {
				continue
			}
		}
		if m := rprt.FindStringSubmatch(l); m != nil {
			if m[1] != "" {
				rep.Values = append(rep.Values, clean(m[1], keys))
			}
			rep.Code, _ = strconv.Atoi(m[2])
			return rep, nil
		}
		rep.Values = append(rep.Values, clean(l, keys))
	}
}

// clean strips a known ERP key and the control bytes upstream embeds in a
// few listings.
func clean(l string, keys map[string]bool) string {
	if k, v, ok := strings.Cut(l, ": "); ok && keys[k] {
		l = v
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return -1
		}
		return r
	}, l)
}
