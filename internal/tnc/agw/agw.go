// Package agw is a client of the AGWPE TCP/IP API as implemented by Direwolf
// (src/server.c). radio-ctl is Direwolf's only AGW client: raw-frame
// monitoring ('k') feeds APRS and the monitor, raw sends ('K') carry APRS,
// and the connected-mode calls ('X' 'C' 'v' 'D' 'd' 'Y') drive AX.25
// sessions through Direwolf's v2.2 state machine.
//
// Reference: AGWPE TCP/IP API Tutorial (on7lds.net/42/sites/default/files/AGWPEAPI.HTM).
package agw

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// HeaderLen is the fixed AGW header size.
const HeaderLen = 36

// Frame is one AGW message.
type Frame struct {
	Port     int
	Kind     byte
	PID      byte
	CallFrom string
	CallTo   string
	Data     []byte
}

// MarshalBinary encodes f.
func (f *Frame) MarshalBinary() ([]byte, error) {
	if len(f.CallFrom) > 9 || len(f.CallTo) > 9 {
		return nil, errors.New("agw: callsign longer than 9 characters")
	}
	b := make([]byte, HeaderLen+len(f.Data))
	b[0] = byte(f.Port)
	b[4] = f.Kind
	b[6] = f.PID
	copy(b[8:18], f.CallFrom)
	copy(b[18:28], f.CallTo)
	binary.LittleEndian.PutUint32(b[28:32], uint32(len(f.Data)))
	copy(b[HeaderLen:], f.Data)
	return b, nil
}

func cstr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSpace(string(b))
}

// MaxData bounds a frame's data (Direwolf's AX25_MAX_PACKET_LEN is far below).
const MaxData = 64 << 10

// ReadFrame reads one AGW message.
func ReadFrame(r io.Reader) (*Frame, error) {
	var h [HeaderLen]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(h[28:32])
	if n > MaxData {
		return nil, fmt.Errorf("agw: data length %d too large", n)
	}
	f := &Frame{Port: int(h[0]), Kind: h[4], PID: h[6], CallFrom: cstr(h[8:18]), CallTo: cstr(h[18:28])}
	if n > 0 {
		f.Data = make([]byte, n)
		if _, err := io.ReadFull(r, f.Data); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// Client is a connection to Direwolf's AGW port.
type Client struct {
	conn net.Conn
	wmu  sync.Mutex

	mu      sync.Mutex
	waiting map[byte][]chan *Frame // replies by kind, FIFO
	events  chan *Frame
	err     error
	done    chan struct{}
}

// Replies to requests are matched by kind; everything else is an event.
var replyKinds = map[byte]bool{'R': true, 'G': true, 'g': true, 'X': true, 'Y': true, 'y': true}

// Dial connects to addr (e.g. 127.0.0.1:8000).
func Dial(ctx context.Context, addr string) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return NewClient(conn), nil
}

// NewClient wraps an established connection.
func NewClient(conn net.Conn) *Client {
	c := &Client{conn: conn, waiting: map[byte][]chan *Frame{}, events: make(chan *Frame, 1024), done: make(chan struct{})}
	go c.read()
	return c
}

// Events delivers unsolicited frames ('K' raw received, 'C' connected,
// 'D' data, 'd' disconnected, 'T' transmitted, monitor frames). It is
// closed when the connection ends. A consumer that falls 1024 frames behind
// loses frames rather than stalling the connection.
func (c *Client) Events() <-chan *Frame { return c.events }

// Done is closed when the connection ends; Err then says why.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is the terminal error.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection.
func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) read() {
	br := bufio.NewReader(c.conn)
	var err error
	for {
		var f *Frame
		f, err = ReadFrame(br)
		if err != nil {
			break
		}
		if replyKinds[f.Kind] {
			c.mu.Lock()
			q := c.waiting[f.Kind]
			if len(q) > 0 {
				ch := q[0]
				c.waiting[f.Kind] = q[1:]
				c.mu.Unlock()
				ch <- f
				continue
			}
			c.mu.Unlock()
		}
		select {
		case c.events <- f:
		default:
		}
	}
	c.mu.Lock()
	c.err = err
	for _, q := range c.waiting {
		for _, ch := range q {
			close(ch)
		}
	}
	c.waiting = map[byte][]chan *Frame{}
	c.mu.Unlock()
	close(c.events)
	close(c.done)
}

func (c *Client) send(f *Frame) error {
	b, err := f.MarshalBinary()
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = c.conn.Write(b)
	return err
}

// request sends f and waits for the reply of kind reply.
func (c *Client) request(ctx context.Context, f *Frame, reply byte) (*Frame, error) {
	ch := make(chan *Frame, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, c.err
	}
	c.waiting[reply] = append(c.waiting[reply], ch)
	c.mu.Unlock()
	if err := c.send(f); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errors.New("agw: connection closed")
		}
		return r, nil
	case <-ctx.Done():
		c.mu.Lock()
		q := c.waiting[reply]
		for i, w := range q {
			if w == ch {
				c.waiting[reply] = append(q[:i], q[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
		return nil, fmt.Errorf("agw: no %q reply: %w", reply, ctx.Err())
	}
}

// Version returns the server's version ('R').
func (c *Client) Version(ctx context.Context) (major, minor int, err error) {
	r, err := c.request(ctx, &Frame{Kind: 'R'}, 'R')
	if err != nil {
		return 0, 0, err
	}
	if len(r.Data) < 8 {
		return 0, 0, errors.New("agw: short version reply")
	}
	return int(binary.LittleEndian.Uint32(r.Data[0:4])), int(binary.LittleEndian.Uint32(r.Data[4:8])), nil
}

// Ports lists the radio ports ('G'): "Port1 ...", one per Direwolf channel.
func (c *Client) Ports(ctx context.Context) ([]string, error) {
	r, err := c.request(ctx, &Frame{Kind: 'G'}, 'G')
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(cstr(r.Data), ";"), ";")
	if len(parts) < 1 {
		return nil, errors.New("agw: bad port info")
	}
	return parts[1:], nil
}

// MonitorRaw toggles raw-frame monitoring ('k'). Direwolf then sends a 'K'
// event for every received frame; Data[0] is the port (KISS-style) and
// Data[1:] the AX.25 frame without FCS.
func (c *Client) MonitorRaw() error { return c.send(&Frame{Kind: 'k'}) }

// Monitor toggles formatted monitoring ('m'), which includes 'T' frames for
// what Direwolf transmits.
func (c *Client) Monitor() error { return c.send(&Frame{Kind: 'm'}) }

// SendRaw transmits a raw AX.25 frame (no FCS) on port ('K').
func (c *Client) SendRaw(port int, frame []byte) error {
	return c.send(&Frame{Port: port, Kind: 'K', Data: append([]byte{0}, frame...)})
}

// Register registers call for connected mode ('X'): incoming connections
// to it are accepted.
func (c *Client) Register(ctx context.Context, call string) error {
	r, err := c.request(ctx, &Frame{Kind: 'X', CallFrom: call}, 'X')
	if err != nil {
		return err
	}
	if len(r.Data) < 1 || r.Data[0] != 1 {
		return fmt.Errorf("agw: registering %s refused (already in use?)", call)
	}
	return nil
}

// Unregister removes a registration ('x').
func (c *Client) Unregister(call string) error { return c.send(&Frame{Kind: 'x', CallFrom: call}) }

// Connect starts a connected-mode session from → to on port, through the
// digipeaters in via ('C', or 'v' with a path). The outcome arrives as a
// 'C' (connected) or 'd' (failed) event.
func (c *Client) Connect(port int, from, to string, via []string) error {
	if len(via) == 0 {
		return c.send(&Frame{Port: port, Kind: 'C', PID: 0xf0, CallFrom: from, CallTo: to})
	}
	if len(via) > 7 {
		return errors.New("agw: at most 7 digipeaters")
	}
	data := []byte{byte(len(via))}
	for _, v := range via {
		var b [10]byte
		copy(b[:], v)
		data = append(data, b[:]...)
	}
	return c.send(&Frame{Port: port, Kind: 'v', PID: 0xf0, CallFrom: from, CallTo: to, Data: data})
}

// SendData sends data on an established session ('D').
func (c *Client) SendData(port int, from, to string, data []byte) error {
	return c.send(&Frame{Port: port, Kind: 'D', PID: 0xf0, CallFrom: from, CallTo: to, Data: data})
}

// Disconnect ends a session ('d').
func (c *Client) Disconnect(port int, from, to string) error {
	return c.send(&Frame{Port: port, Kind: 'd', CallFrom: from, CallTo: to})
}

// Outstanding returns the frames still queued for a session ('Y').
func (c *Client) Outstanding(ctx context.Context, port int, from, to string) (int, error) {
	r, err := c.request(ctx, &Frame{Port: port, Kind: 'Y', CallFrom: from, CallTo: to}, 'Y')
	if err != nil {
		return 0, err
	}
	if len(r.Data) < 4 {
		return 0, errors.New("agw: short 'Y' reply")
	}
	return int(binary.LittleEndian.Uint32(r.Data)), nil
}
