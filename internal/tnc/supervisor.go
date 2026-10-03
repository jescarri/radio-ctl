package tnc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Supervisor states.
const (
	StateStopped  = "stopped"
	StateStarting = "starting"
	StateRunning  = "running"
	StateBackoff  = "restarting" // crashed; waiting to restart
	StateFailed   = "failed"     // cannot start (binary missing, bad config)
)

// procSpec is what one run of the child needs.
type procSpec struct {
	Binary string
	Dir    string // working directory (holds direwolf.conf and tx.fifo)
	Conf   string // file contents
}

// supervisor keeps one Direwolf process alive.
type supervisor struct {
	log *slog.Logger
	// onState is called on every state change (no lock held).
	onState func(state, msg string)
	// onLine gets every output line (no lock held).
	onLine func(line string)
	// ready is called once per start when the process is up (before the
	// AGW client connects); it may return an error to restart.
	ready func(ctx context.Context) error

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	state  string
	msg    string
	pid    int
	starts int
}

func (s *supervisor) set(state, msg string) {
	s.mu.Lock()
	s.state, s.msg = state, msg
	s.mu.Unlock()
	if s.onState != nil {
		s.onState(state, msg)
	}
}

func (s *supervisor) status() (state, msg string, pid, starts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	if st == "" {
		st = StateStopped
	}
	return st, s.msg, s.pid, s.starts
}

// start launches the supervision loop (stopping a previous one first).
func (s *supervisor) start(spec procSpec) {
	s.stop()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.mu.Lock()
	s.cancel, s.done = cancel, done
	s.mu.Unlock()
	go func() {
		defer close(done)
		s.loop(ctx, spec)
	}()
}

// stop ends the process (SIGTERM, then SIGKILL after 3 s) and waits.
func (s *supervisor) stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	s.set(StateStopped, "")
}

func (s *supervisor) loop(ctx context.Context, spec procSpec) {
	bin, err := exec.LookPath(spec.Binary)
	if err != nil {
		s.set(StateFailed, "direwolf not found ("+spec.Binary+"): install it (apt install direwolf, ≥ 1.7)")
		return
	}
	if err := os.MkdirAll(spec.Dir, 0o700); err != nil {
		s.set(StateFailed, err.Error())
		return
	}
	conf := filepath.Join(spec.Dir, "direwolf.conf")
	if err := os.WriteFile(conf, []byte(spec.Conf), 0o600); err != nil {
		s.set(StateFailed, err.Error())
		return
	}
	backoff := time.Second
	for ctx.Err() == nil {
		s.set(StateStarting, "")
		started := time.Now()
		err := s.runOnce(ctx, bin, spec.Dir, conf)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		msg := "direwolf exited"
		if err != nil {
			msg += ": " + err.Error()
		}
		s.log.Warn("tnc: "+msg, "restart_in", backoff)
		s.set(StateBackoff, msg)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (s *supervisor) runOnce(ctx context.Context, bin, dir, conf string) error {
	// -t 0: no colour; -q d: no APRS decoding printout (radio-ctl decodes);
	// -a 10: audio statistics every 10 s (receive levels per channel).
	cmd := exec.Command(bin, "-c", conf, "-t", "0", "-q", "d", "-a", "10")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		return err
	}
	s.mu.Lock()
	s.pid = cmd.Process.Pid
	s.starts++
	s.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 4096), 64<<10)
		for sc.Scan() {
			if s.onLine != nil {
				s.onLine(sc.Text())
			}
		}
	}()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); pw.Close() }()

	readyCtx, cancelReady := context.WithCancel(ctx)
	defer cancelReady()
	readyErr := make(chan error, 1)
	go func() {
		if s.ready == nil {
			readyErr <- nil
			return
		}
		readyErr <- s.ready(readyCtx)
	}()
	for {
		select {
		case err := <-exited:
			s.mu.Lock()
			s.pid = 0
			s.mu.Unlock()
			return err
		case err := <-readyErr:
			if err != nil {
				s.log.Warn("tnc: direwolf did not come up", "err", err)
				terminate(cmd, exited)
				return err
			}
			s.set(StateRunning, "")
			readyErr = nil
		case <-ctx.Done():
			terminate(cmd, exited)
			s.mu.Lock()
			s.pid = 0
			s.mu.Unlock()
			return nil
		}
	}
}

func terminate(cmd *exec.Cmd, exited <-chan error) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
}

// --- Direwolf output -------------------------------------------------------------------

var (
	// "W1AW audio level = 50(14/14)    _||||||__", printed just before the
	// packet line "[0.3] W1AW>APDW17,...", which carries the channel.
	reHeard = regexp.MustCompile(`^(\S+) audio level = (\d+)\((\d+)/(\d+)\)`)
	rePkt   = regexp.MustCompile(`^\[(\d+)[.\d]*\]`)
	// "ADEVICE0: Sample rate approx. 48.0 k, 0 errors, receive audio levels CH0 34, CH1 12"
	reStats = regexp.MustCompile(`receive audio levels? CH0 (\d+)(?:, CH1 (\d+))?`)
)

// ChannelLevel is Direwolf's receive audio level for one channel (0–100;
// about 50 is ideal, User Guide "Adjust audio levels").
type ChannelLevel struct {
	Level   int       `json:"level"`
	Mark    int       `json:"mark,omitempty"`
	Space   int       `json:"space,omitempty"`
	From    string    `json:"from,omitempty"` // station of the last heard packet
	Updated time.Time `json:"updated,omitzero"`
}

// levelParser follows Direwolf's output.
type levelParser struct {
	pending *ChannelLevel
	levels  [2]ChannelLevel
}

func (lp *levelParser) line(line string, now time.Time) {
	if m := reHeard.FindStringSubmatch(line); m != nil {
		lv, _ := strconv.Atoi(m[2])
		mk, _ := strconv.Atoi(m[3])
		sp, _ := strconv.Atoi(m[4])
		lp.pending = &ChannelLevel{Level: lv, Mark: mk, Space: sp, From: m[1], Updated: now}
		return
	}
	if m := rePkt.FindStringSubmatch(line); m != nil && lp.pending != nil {
		if ch, _ := strconv.Atoi(m[1]); ch >= 0 && ch < 2 {
			lp.levels[ch] = *lp.pending
		}
		lp.pending = nil
		return
	}
	if m := reStats.FindStringSubmatch(line); m != nil {
		for i, v := range m[1:] {
			if v == "" {
				continue
			}
			n, _ := strconv.Atoi(v)
			lp.levels[i] = ChannelLevel{Level: n, Updated: now}
		}
	}
}

// isProblem flags output lines worth a warning.
func isProblem(line string) bool {
	l := strings.ToLower(line)
	if strings.Contains(l, "agw client application") {
		return false // radio-ctl's own AGW connection closing on stop/restart
	}
	return strings.Contains(l, "error") || strings.Contains(l, "could not") || strings.Contains(l, "fatal") ||
		strings.Contains(l, "failed")
}

var errNotRunning = errors.New("tnc: direwolf is not running")
