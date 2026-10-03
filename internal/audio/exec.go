package audio

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// The exec backend runs alsa-utils' arecord/aplay and moves raw PCM over a
// pipe. It is the fallback for when the pure-Go binding cannot open a device
// (and it accepts any ALSA name, including plughw: and PipeWire's "pipewire").
// Still cgo-free: radio-ctl only reads and writes pipes.

// pipeBytes shrinks the pipe so it adds about one period of latency instead
// of the default 64 KiB (≈ 340 ms of stereo audio).
const pipeBytes = 4096

type execPCM struct {
	cmd     *exec.Cmd
	r       io.ReadCloser
	w       io.WriteCloser
	bytes   []byte
	latency time.Duration
	once    sync.Once
}

func alsaArgs(dev string, bufferUS int) []string {
	return []string{"-q", "-D", dev, "-t", "raw", "-f", "S16_LE", "-r", strconv.Itoa(Rate), "-c", strconv.Itoa(Channels),
		"--period-time=" + strconv.Itoa(int(Period/time.Microsecond)), "--buffer-time=" + strconv.Itoa(bufferUS)}
}

func shrinkPipe(f any) {
	if pf, ok := f.(*os.File); ok {
		_, _ = unix.FcntlInt(pf.Fd(), unix.F_SETPIPE_SZ, pipeBytes)
	}
}

// OpenExecCapture starts `arecord` on dev.
func OpenExecCapture(dev string) (Source, error) {
	cmd := exec.Command("arecord", alsaArgs(dev, 80000)...)
	cmd.Stderr = os.Stderr
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	shrinkPipe(r)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("audio: arecord: %w", err)
	}
	return &execPCM{cmd: cmd, r: r}, nil
}

// OpenExecPlayback starts `aplay` on dev with 40 ms of device buffering.
func OpenExecPlayback(dev string) (Sink, error) {
	cmd := exec.Command("aplay", alsaArgs(dev, 40000)...)
	cmd.Stderr = os.Stderr
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	shrinkPipe(w)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("audio: aplay: %w", err)
	}
	return &execPCM{cmd: cmd, w: w, latency: 40*time.Millisecond + time.Duration(pipeBytes/(2*Channels))*time.Second/Rate}, nil
}

func (p *execPCM) Read(buf []int16) error {
	n := len(buf) * 2
	if cap(p.bytes) < n {
		p.bytes = make([]byte, n)
	}
	b := p.bytes[:n]
	if _, err := io.ReadFull(p.r, b); err != nil {
		return fmt.Errorf("audio: arecord: %w", err)
	}
	for i := range buf {
		buf[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return nil
}

func (p *execPCM) Write(buf []int16) error {
	n := len(buf) * 2
	if cap(p.bytes) < n {
		p.bytes = make([]byte, n)
	}
	b := p.bytes[:n]
	for i, s := range buf {
		binary.LittleEndian.PutUint16(b[2*i:], uint16(s))
	}
	if _, err := p.w.Write(b); err != nil {
		return fmt.Errorf("audio: aplay: %w", err)
	}
	return nil
}

func (p *execPCM) Latency() time.Duration { return p.latency }

func (p *execPCM) Close() error {
	p.once.Do(func() {
		if p.w != nil {
			p.w.Close()
		}
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(unix.SIGTERM)
		}
		done := make(chan struct{})
		go func() { _ = p.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = p.cmd.Process.Kill()
			<-done
		}
	})
	return nil
}
