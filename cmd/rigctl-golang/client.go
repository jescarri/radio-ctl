// Command rigctl-golang is a rigctl-compatible client for the radio-ctl
// rigctld endpoint (T6). It speaks the same line-based wire protocol as
// upstream rigctl against a rigctld server, so existing scripts and muscle
// memory carry over: short-form letters, long names, and ERP/hex commands.
package main

import (
	"bufio"
	"net"
	"strings"
	"time"
)

// Client is one connection to a rigctld endpoint. It is not goroutine-safe;
// use it sequentially (one command at a time), matching upstream rigctl.
type Client struct {
	conn net.Conn
	r    *bufio.Reader
}

// Dial connects to endpoint (host:port) with the given timeout.
func Dial(endpoint string, timeout time.Duration) (*Client, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := net.DialTimeout("tcp", endpoint, timeout)
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, r: bufio.NewReaderSize(conn, 4096)}, nil
}

// Send transmits one command line (LF-terminated) and reads the response lines
// until the success/ack terminator. It returns all lines in order, including
// the final RPRT/OK/ERR line. The client does not interpret the terminator;
// callers decide how to render it.
func (c *Client) Send(line string, timeout time.Duration) ([]string, error) {
	if timeout > 0 {
		_ = c.conn.SetDeadline(time.Now().Add(timeout))
	}
	if _, err := c.conn.Write([]byte(line + "\n")); err != nil {
		return nil, err
	}

	var out []string
	for {
		l, rerr := c.r.ReadString('\n')
		if len(l) > 0 {
			out = append(out, strings.TrimRight(l, "\r\n"))
		}
		if rerr != nil {
			return out, rerr
		}
		if isTerminator(out[len(out)-1]) {
			return out, nil
		}
	}
}

// Close tears down the connection.
func (c *Client) Close() error { return c.conn.Close() }

// isTerminator reports whether a response line ends the exchange: an RPRT code
// (modern) or OK/ERR (legacy 4.x). Multi-line commands (e.g. \dump_state,
// \get_channel) send value lines first, then one of these terminators.
func isTerminator(line string) bool {
	switch {
	case line == "OK", line == "ERR":
		return true
	}
	if strings.HasPrefix(line, "RPRT ") {
		return true
	}
	return false
}
