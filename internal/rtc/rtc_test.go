package rtc

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/txarb"
)

// The whole browser path against FakeRig: a Pion client stands in for the
// browser. Never pointed at a real radio.

type harness struct {
	srv  *Server
	arb  *txarb.Arbiter
	f    *transport.FakeRig
	sink *audio.NullSink
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Timeout: 200 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link, AllowTransmit: true})
	if err != nil {
		t.Fatal(err)
	}
	sink := &audio.NullSink{Keep: true}
	hub := audio.New(audio.Config{
		OpenCapture:  func() (audio.Source, error) { return &audio.FakeSource{}, nil },
		OpenPlayback: func() (audio.Sink, error) { return sink, nil },
		Squelch:      audio.SquelchOff,
	})
	ctx, cancel := context.WithCancel(context.Background())
	go hub.Run(ctx)
	arb := txarb.New(txarb.Config{Rig: r, Player: hub.Player(), Callsign: func() string { return "XE1ABC" }})
	arb.SetEnabled(true)
	srv, err := NewServer(Config{UDP: "127.0.0.1:0", Hub: hub, Arbiter: arb})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.Close()
		arb.Close()
		cancel()
		r.Close()
	})
	return &harness{srv: srv, arb: arb, f: f, sink: sink}
}

func (h *harness) keyed() bool {
	var on bool
	h.f.Snapshot(func(f *transport.FakeRig) { on = f.PTT })
	return on
}

type client struct {
	pc      *webrtc.PeerConnection
	dc      *webrtc.DataChannel
	mic     *webrtc.TrackLocalStaticSample
	packets [2]atomic.Int64
	replies chan map[string]any
	open    chan struct{}
}

func newClient(t *testing.T, h *harness) (*client, string) {
	t.Helper()
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: pcmu, PayloadType: 0}, webrtc.RTPCodecTypeAudio); err != nil {
		t.Fatal(err)
	}
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(true)
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	c := &client{pc: pc, replies: make(chan map[string]any, 16), open: make(chan struct{})}
	t.Cleanup(func() { pc.Close() })
	var trs [2]*webrtc.RTPTransceiver
	for i := range trs {
		if trs[i], err = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatal(err)
		}
	}
	if c.mic, err = webrtc.NewTrackLocalStaticSample(pcmu, "mic", "browser"); err != nil {
		t.Fatal(err)
	}
	if _, err = pc.AddTransceiverFromTrack(c.mic, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly}); err != nil {
		t.Fatal(err)
	}
	pc.OnTrack(func(tr *webrtc.TrackRemote, rcv *webrtc.RTPReceiver) {
		idx := 0
		if rcv == trs[1].Receiver() {
			idx = 1
		}
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			c.packets[idx].Add(1)
		}
	})
	if c.dc, err = pc.CreateDataChannel("ptt", nil); err != nil {
		t.Fatal(err)
	}
	c.dc.OnOpen(func() { close(c.open) })
	c.dc.OnMessage(func(m webrtc.DataChannelMessage) {
		var v map[string]any
		_ = json.Unmarshal(m.Data, &v)
		c.replies <- v
	})
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	id, answer, err := h.srv.Offer(context.Background(), pc.LocalDescription().SDP, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.open:
	case <-time.After(5 * time.Second):
		t.Fatal("data channel never opened")
	}
	return c, id
}

func (c *client) ptt(on bool, seq int) {
	b, _ := json.Marshal(map[string]any{"ptt": on, "seq": seq})
	_ = c.dc.SendText(string(b))
}

func (c *client) reply(t *testing.T) map[string]any {
	t.Helper()
	select {
	case r := <-c.replies:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("no reply on the ptt channel")
	}
	return nil
}

func TestSessionAudioAndPTT(t *testing.T) {
	h := newHarness(t)
	c, id := newClient(t, h)

	// Downlink: both bands stream.
	deadline := time.Now().Add(3 * time.Second)
	for (c.packets[0].Load() < 10 || c.packets[1].Load() < 10) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if c.packets[0].Load() < 10 || c.packets[1].Load() < 10 {
		t.Fatalf("downlink packets main=%d sub=%d", c.packets[0].Load(), c.packets[1].Load())
	}

	// Mic: a steady tone, as a browser would send it.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(20 * time.Millisecond)
		defer tk.Stop()
		pkt := make([]byte, 160)
		for i := range pkt {
			pkt[i] = audio.ULawEncode(int16(8000 * (1 - 2*float64(i%8/4))))
		}
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				_ = c.mic.WriteSample(media.Sample{Data: pkt, Duration: 20 * time.Millisecond})
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()

	// Key: heartbeats every 100 ms.
	c.ptt(true, 1)
	if r := c.reply(t); r["state"] != "on" {
		t.Fatalf("key reply %v", r)
	}
	if !h.keyed() {
		t.Fatal("radio not keyed")
	}
	for i := 2; i < 10; i++ {
		time.Sleep(100 * time.Millisecond)
		c.ptt(true, i)
	}
	if !h.keyed() {
		t.Fatal("unkeyed despite heartbeats")
	}
	// The mic reached DATA IN (left channel).
	loud := 0
	for i, s := range h.sink.Written() {
		if i%2 == 0 && (s > 2000 || s < -2000) {
			loud++
		}
	}
	if loud < audio.Rate/10 {
		t.Fatalf("only %d loud TX samples", loud)
	}
	c.ptt(false, 10)
	if r := c.reply(t); r["state"] != "off" {
		t.Fatalf("unkey reply %v", r)
	}
	if h.keyed() {
		t.Fatal("still keyed after release")
	}

	// Dead-man: key, then stop heartbeating (a frozen tab).
	c.ptt(true, 11)
	if r := c.reply(t); r["state"] != "on" {
		t.Fatalf("re-key reply %v", r)
	}
	start := time.Now()
	for h.keyed() && time.Since(start) < 2*time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	if d := time.Since(start); h.keyed() || d > 650*time.Millisecond {
		t.Fatalf("dead-man unkeyed after %v (keyed=%v), want ≤ 600 ms", d, h.keyed())
	}

	// Hang-up while keyed unkeys too.
	c.ptt(true, 12)
	c.reply(t)
	if err := h.srv.Hangup(id); err != nil {
		t.Fatal(err)
	}
	if h.keyed() {
		t.Fatal("keyed after hang-up")
	}
	if len(h.srv.Sessions()) != 0 {
		t.Fatal("session not removed")
	}
}

func TestPeerDisappearsWhileKeyed(t *testing.T) {
	h := newHarness(t)
	c, _ := newClient(t, h)
	c.ptt(true, 1)
	if r := c.reply(t); r["state"] != "on" {
		t.Fatalf("key reply %v", r)
	}
	// Keep heartbeating, then kill the "browser" outright.
	go func() {
		for i := 2; i < 5; i++ {
			c.ptt(true, i)
			time.Sleep(100 * time.Millisecond)
		}
		c.pc.Close()
	}()
	deadline := time.Now().Add(3 * time.Second)
	for h.keyed() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.keyed() {
		t.Fatal("still keyed after the peer vanished")
	}
}
