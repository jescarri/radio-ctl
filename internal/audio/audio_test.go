package audio

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseDeviceSpec(t *testing.T) {
	for in, want := range map[string]DeviceSpec{
		"hw:CARD=CODEC,DEV=0":             {Card: "CODEC"},
		"hw:CODEC":                        {Card: "CODEC"},
		"hw:1,0":                          {Card: "1"},
		"hw:Loopback,1,0":                 {Card: "Loopback", Device: 1},
		"hw:CARD=Loopback,DEV=1,SUBDEV=2": {Card: "Loopback", Device: 1, Subdevice: 2},
	} {
		got, err := ParseDeviceSpec(in)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"plughw:CODEC", "hw:", "default", "hw:CODEC,x", "hw:FOO=1"} {
		if _, err := ParseDeviceSpec(bad); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestULawRoundTrip(t *testing.T) {
	if ULawEncode(0) != ULawSilence {
		t.Fatalf("encode(0) = %#x", ULawEncode(0))
	}
	for _, v := range []int16{0, 1, -1, 100, -100, 1000, -1000, 8000, -8000, 32000, -32000, 32767, -32768} {
		got := ULawDecode(ULawEncode(v))
		tol := math.Max(8, math.Abs(float64(v))/16) // µ-law: ~4 bits of mantissa
		if math.Abs(float64(got)-float64(v)) > tol {
			t.Errorf("%d -> %d", v, got)
		}
	}
}

func tone(hz float64, amp float64, n int, phase0 int) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*hz*float64(i+phase0)/Rate))
	}
	return out
}

func rms(p []int16) float64 {
	var s float64
	for _, v := range p {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(len(p)))
}

func TestResamplerPassesVoiceRejectsAliases(t *testing.T) {
	run := func(hz float64) float64 {
		var d Decimator
		var out []int16
		for blk := 0; blk < 50; blk++ { // 0.5 s in 10 ms blocks
			out = d.Process(tone(hz, 0.5, PeriodFrames, blk*PeriodFrames), out)
		}
		if len(out) != 50*PeriodFrames/Ratio48to8 {
			t.Fatalf("decimated %d samples", len(out))
		}
		return rms(out[len(out)/2:]) / (0.5 * 32767 / math.Sqrt2)
	}
	if g := run(1000); g < 0.95 || g > 1.05 {
		t.Errorf("1 kHz gain %.3f", g)
	}
	if g := run(6000); g > 0.01 { // would alias to 2 kHz
		t.Errorf("6 kHz leaks %.4f", g)
	}

	// 8 kHz -> 48 kHz keeps a 1 kHz tone and its level.
	var p Interpolator
	in := make([]int16, 800)
	for i := range in {
		in[i] = int16(0.5 * 32767 * math.Sin(2*math.Pi*1000*float64(i)/8000))
	}
	up := p.Process(in, nil)
	if len(up) != len(in)*Ratio48to8 {
		t.Fatalf("interpolated %d", len(up))
	}
	if g := rms(up[len(up)/2:]) / (0.5 * 32767 / math.Sqrt2); g < 0.95 || g > 1.05 {
		t.Errorf("interpolated 1 kHz gain %.3f", g)
	}
}

func TestSoftSquelchFollowsFakeReceiver(t *testing.T) {
	src := &FakeSource{On: time.Second, Off: time.Second, Unpaced: true}
	sq := [2]*softSquelch{newSoftSquelch(SoftSquelchConfig{}), newSoftSquelch(SoftSquelchConfig{})}
	buf := make([]int16, BlockSamples)
	var openMain, openSub int
	for blk := 0; blk < 200; blk++ { // 2 s: 1 s signal, 1 s hiss
		if err := src.Read(buf); err != nil {
			t.Fatal(err)
		}
		m, s := sq[0].block(buf, 0), sq[1].block(buf, 1)
		if blk >= 20 && blk < 100 && !m {
			t.Fatalf("MAIN closed during the signal at block %d (hiss %.1f dBFS)", blk, sq[0].lastDB)
		}
		if blk >= 150 && m {
			t.Fatalf("MAIN open in hiss at block %d (%.1f dBFS)", blk, sq[0].lastDB)
		}
		if m {
			openMain++
		}
		if s {
			openSub++
		}
	}
	if openSub != 0 {
		t.Errorf("SUB (hiss only) opened %d times", openSub)
	}
	// The hang time keeps MAIN open a little past the signal (300 ms).
	if openMain < 100 || openMain > 140 {
		t.Errorf("MAIN open for %d blocks", openMain)
	}
}

func TestGateRules(t *testing.T) {
	cases := []struct {
		ov, sq, mode string
		sat, open    bool
		want         bool
	}{
		{GateAuto, SquelchSoftware, "FM", false, false, false},
		{GateAuto, SquelchSoftware, "FM", false, true, true},
		{GateAuto, SquelchSoftware, "FM", true, false, true}, // satellite mode: always open
		{GateOpen, SquelchSoftware, "FM", false, false, true},
		{GateAuto, SquelchSoftware, "USB", false, false, true}, // software squelch is FM only
		{GateAuto, SquelchFTDI, "USB", false, false, false},    // the radio's squelch works on SSB
		{GateAuto, SquelchOff, "FM", false, false, true},
	}
	for _, c := range cases {
		if got := gateFor(c.ov, c.sat, c.sq, c.mode, c.open); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestParseSquelch(t *testing.T) {
	for in, want := range map[string]string{"hardware": SquelchFTDI, "ftdi": SquelchFTDI, "HW": SquelchFTDI,
		"software": SquelchSoftware, "off": SquelchOff} {
		if got, err := ParseSquelch(in); err != nil || got != want {
			t.Errorf("ParseSquelch(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseSquelch("hiss"); err == nil {
		t.Error("unknown source accepted")
	}
}

// TestHubHardwareSquelch: with the FTDI source the gate follows SetSquelch
// (not the audio), starts closed, and satellite mode still bypasses it.
func TestHubHardwareSquelch(t *testing.T) {
	type ev struct {
		b    Band
		open bool
	}
	evs := make(chan ev, 100)
	var sat atomic.Bool
	h := New(Config{
		OpenCapture: func() (Source, error) { return &FakeSource{Unpaced: true}, nil },
		Squelch:     "hardware",
		Radio:       func() RadioContext { return RadioContext{SatMode: sat.Load(), Mode: [2]string{"USB", "FM"}} },
		OnSquelch: func(b Band, open bool, src string) {
			if src != SquelchFTDI {
				t.Errorf("source %q", src)
			}
			evs <- ev{b, open}
		},
	})
	if h.Status().Squelch != SquelchFTDI {
		t.Fatalf("squelch source %q", h.Status().Squelch)
	}
	tap := h.Subscribe("t", 1000, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	waitGate := func(want [2]bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case b := <-tap.C():
				if b.Open == want {
					return
				}
			case <-deadline:
				t.Fatalf("gate never became %v", want)
			}
		}
	}
	waitGate([2]bool{false, false}) // closed until the lines say otherwise
	h.SetSquelch(Main, true)        // MAIN on SSB: the radio's squelch still gates it
	waitGate([2]bool{true, false})
	h.SetSquelch(Main, false)
	h.SetSquelch(Sub, true)
	waitGate([2]bool{false, true})
	h.SetSquelch(Sub, false)
	sat.Store(true)
	waitGate([2]bool{true, true})
	cancel()
	var got []ev
	for len(evs) > 0 {
		got = append(got, <-evs)
	}
	want := []ev{{Main, false}, {Sub, false}, {Main, true}, {Main, false}, {Sub, true}, {Sub, false}}
	if len(got) != len(want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events %v, want %v", got, want)
		}
	}
}

func TestHubFanOutAndSlowConsumer(t *testing.T) {
	var squelch []bool
	h := New(Config{
		OpenCapture: func() (Source, error) { return &FakeSource{Unpaced: true}, nil },
		Squelch:     SquelchSoftware,
		OnSquelch: func(b Band, open bool, _ string) {
			if b == Main {
				squelch = append(squelch, open)
			}
		},
	})
	fast := h.Subscribe("fast", 1000, false)
	slow := h.Subscribe("slow", 2, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	var seq uint64
	for range 900 { // 9 s of audio: signal, hiss, signal
		b := <-fast.C()
		if b.Seq != seq+1 {
			t.Fatalf("fast tap gap: %d after %d", b.Seq, seq)
		}
		seq = b.Seq
		if len(b.RX) != BlockSamples {
			t.Fatalf("block of %d samples", len(b.RX))
		}
	}
	cancel()
	<-done
	if slow.Dropped() == 0 {
		t.Error("the slow tap dropped nothing")
	}
	if _, ok := <-fast.C(); ok {
		// drain: the channel must be closed after Run returns
		for range fast.C() {
		}
	}
	// open (signal) → closed (hiss) → open (signal)
	if len(squelch) < 3 || !squelch[0] || squelch[1] || !squelch[2] {
		t.Errorf("MAIN squelch transitions %v", squelch)
	}
}

func TestHubTXTap(t *testing.T) {
	sink := &NullSink{}
	h := New(Config{
		OpenCapture:  func() (Source, error) { return &FakeSource{}, nil },
		OpenPlayback: func() (Sink, error) { return sink, nil },
	})
	tap := h.Subscribe("recorder", 100, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	src := &LoopbackSource{ring: newMonoRing(Rate)}
	src.Activate(true)
	stereo := make([]int16, 50*BlockSamples)
	for i := 0; i < len(stereo); i += 2 {
		stereo[i], stereo[i+1] = 777, -5 // right channel must be dropped
	}
	src.Push(stereo)
	h.Player().SetSource(src)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case b := <-tap.C():
			if len(b.TX) == PeriodFrames && b.TX[0] == 777 {
				return
			}
		case <-deadline:
			t.Fatal("TX audio never reached the recorder tap")
		}
	}
}

func TestLoopbackSourceInactiveDiscards(t *testing.T) {
	l := &LoopbackSource{ring: newMonoRing(Rate)}
	l.Push(make([]int16, BlockSamples))
	if l.Pending() != 0 {
		t.Fatal("queued audio while inactive")
	}
	l.Activate(true)
	l.Push([]int16{1000, 2, 3000, 4})
	p := make([]int16, PeriodFrames)
	if !l.ReadTX(p) || p[0] != 1000 || p[1] != 3000 || p[2] != 0 {
		t.Fatalf("got %v", p[:4])
	}
	// Silence (an idle loopback) is never queued.
	l.Push(make([]int16, BlockSamples))
	if l.Pending() != 0 {
		t.Fatal("silence queued")
	}
	l.Push([]int16{5000, 0})
	l.Discard()
	if l.Pending() != 0 {
		t.Fatal("Discard kept audio")
	}
}

func TestVoiceSourceJitterBuffer(t *testing.T) {
	v := NewVoiceSource("voice:x")
	p := make([]int16, PeriodFrames)
	v.Push(make([]int16, 3*PeriodFrames))
	if v.ReadTX(p) {
		t.Fatal("played before the prefill")
	}
	v.Push(make([]int16, 3*PeriodFrames))
	if !v.ReadTX(p) {
		t.Fatal("not playing after the prefill")
	}
	v.Reset()
	if v.Pending() != 0 || v.ReadTX(p) {
		t.Fatal("reset kept audio")
	}
}

func TestUDPForwarder(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	h := New(Config{OpenCapture: func() (Source, error) { return &FakeSource{}, nil }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	fw := &UDPForwarder{Addr: pc.LocalAddr().String()}
	go fw.Run(ctx, h.Subscribe("direwolf", 50, false))
	buf := make([]byte, 65536)
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n != BlockSamples*2 {
		t.Fatalf("datagram of %d bytes, want %d (10 ms S16LE stereo)", n, BlockSamples*2)
	}
	// MAIN starts with the fake 1 kHz tone: sample 1 is non-zero, SUB is hiss.
	if binary.LittleEndian.Uint16(buf[4:]) == 0 {
		t.Error("no audio in the datagram")
	}
}

func TestPlayerReleaseWaitsForDevice(t *testing.T) {
	sink := &NullSink{Keep: true}
	p := NewPlayer(func() (Sink, error) { return sink, nil }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)
	v := NewVoiceSource("v")
	v.Push(tone(1000, 0.5, Rate/2, 0))
	p.SetSource(v)
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := p.Release(false, time.Second); err != nil {
		t.Fatal(err)
	}
	if p.Source() != nil {
		t.Fatal("gate open after Release")
	}
	if d := time.Since(start); d < sink.Latency() {
		t.Fatalf("released in %v, before the device buffer (%v) played out", d, sink.Latency())
	}
}
