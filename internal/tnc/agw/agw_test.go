package agw

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	f := &Frame{Port: 1, Kind: 'D', PID: 0xf0, CallFrom: "VA7RCV-1", CallTo: "W1AW", Data: []byte("hello\r")}
	b, err := f.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != HeaderLen+6 || b[0] != 1 || b[4] != 'D' || b[6] != 0xf0 || binary.LittleEndian.Uint32(b[28:]) != 6 {
		t.Fatalf("% x", b[:HeaderLen])
	}
	g, err := ReadFrame(bytes.NewReader(b))
	if err != nil || g.CallFrom != "VA7RCV-1" || g.CallTo != "W1AW" || string(g.Data) != "hello\r" || g.Port != 1 {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := (&Frame{CallFrom: "TOOLONGCALL"}).MarshalBinary(); err == nil {
		t.Fatal("long call accepted")
	}
	huge := make([]byte, HeaderLen)
	binary.LittleEndian.PutUint32(huge[28:], MaxData+1)
	if _, err := ReadFrame(bytes.NewReader(huge)); err == nil {
		t.Fatal("huge length accepted")
	}
}

// fakeServer answers like Direwolf's server.c.
func fakeServer(t *testing.T) (*Client, chan *Frame, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	got := make(chan *Frame, 16)
	go func() {
		for {
			f, err := ReadFrame(b)
			if err != nil {
				return
			}
			got <- f
			reply := func(r *Frame) {
				buf, _ := r.MarshalBinary()
				b.Write(buf)
			}
			switch f.Kind {
			case 'R':
				d := make([]byte, 8)
				binary.LittleEndian.PutUint32(d, 2005)
				binary.LittleEndian.PutUint32(d[4:], 127)
				reply(&Frame{Kind: 'R', Data: d})
			case 'G':
				reply(&Frame{Kind: 'G', Data: []byte("2;Port1 first soundcard mono;Port2 first soundcard mono;\x00")})
			case 'X':
				reply(&Frame{Kind: 'X', CallFrom: f.CallFrom, Data: []byte{1}})
			case 'Y':
				d := make([]byte, 4)
				binary.LittleEndian.PutUint32(d, 3)
				reply(&Frame{Kind: 'Y', CallFrom: f.CallFrom, CallTo: f.CallTo, Data: d})
			case 'C':
				reply(&Frame{Kind: 'C', CallFrom: f.CallTo, CallTo: f.CallFrom, Data: []byte("*** CONNECTED With Station " + f.CallTo + "\r")})
			}
		}
	}()
	c := NewClient(a)
	t.Cleanup(func() { c.Close(); b.Close() })
	return c, got, b
}

func TestClient(t *testing.T) {
	c, got, srv := fakeServer(t)
	ctx := context.Background()
	if maj, min, err := c.Version(ctx); err != nil || maj != 2005 || min != 127 {
		t.Fatalf("version %d.%d %v", maj, min, err)
	}
	<-got
	ports, err := c.Ports(ctx)
	if err != nil || len(ports) != 2 || ports[1] != "Port2 first soundcard mono" {
		t.Fatalf("ports %q %v", ports, err)
	}
	<-got
	if err := c.Register(ctx, "VA7RCV"); err != nil {
		t.Fatal(err)
	}
	<-got
	if n, err := c.Outstanding(ctx, 0, "VA7RCV", "W1AW"); err != nil || n != 3 {
		t.Fatalf("outstanding %d %v", n, err)
	}
	<-got
	if err := c.SendRaw(0, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if f := <-got; f.Kind != 'K' || !bytes.Equal(f.Data, []byte{0, 1, 2, 3}) {
		t.Fatalf("raw send %+v", f)
	}
	if err := c.Connect(0, "VA7RCV", "W1AW", []string{"RELAY", "WIDE2-1"}); err != nil {
		t.Fatal(err)
	}
	if f := <-got; f.Kind != 'v' || f.Data[0] != 2 || string(bytes.TrimRight(f.Data[11:21], "\x00")) != "WIDE2-1" {
		t.Fatalf("via connect %+v", f)
	}
	if err := c.Connect(0, "VA7RCV", "W1AW", nil); err != nil {
		t.Fatal(err)
	}
	<-got
	select {
	case ev := <-c.Events():
		if ev.Kind != 'C' || ev.CallFrom != "W1AW" {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no connected event")
	}
	// Unsolicited raw frame.
	buf, _ := (&Frame{Kind: 'K', Data: []byte{0, 9}}).MarshalBinary()
	srv.Write(buf)
	if ev := <-c.Events(); ev.Kind != 'K' || ev.Data[1] != 9 {
		t.Fatalf("raw event %+v", ev)
	}
	srv.Close()
	<-c.Done()
	if _, _, err := c.Version(ctx); err == nil {
		t.Fatal("request after close succeeded")
	}
}
