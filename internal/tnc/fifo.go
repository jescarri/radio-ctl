package tnc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/audio"
)

// Direwolf 1.7 can only play into an ALSA device. Instead of requiring the
// snd-aloop kernel module (root), radio-ctl points Direwolf's output at the
// ALSA "file" plugin writing raw S16LE stereo into a FIFO in Direwolf's
// working directory ("file:FILE=tx.fifo"; Direwolf truncates device names
// at about 30 characters, hence the relative path). The plugin's slave is
// the null device, so Direwolf writes each transmission as a burst and
// unkeys early; the TX arbiter's drain-before-unkey plays the queued audio
// out before the radio unkeys (ADR-0001 §3).

// FIFOName is the FIFO's name inside the TNC directory.
const FIFOName = "tx.fifo"

// fifoDevice is Direwolf's ADEVICE output for the FIFO.
const fifoDevice = "file:FILE=" + FIFOName

// makeFIFO (re)creates the FIFO.
func makeFIFO(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeNamedPipe != 0 {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if err := unix.Mkfifo(path, 0o600); err != nil {
		return fmt.Errorf("tnc: mkfifo %s: %w", path, err)
	}
	return nil
}

// fifoSource reads S16LE stereo from the FIFO as an audio.Source. It opens
// the FIFO read-write so the open never blocks and a writer closing (Direwolf
// restarting) is not end-of-file.
type fifoSource struct {
	f    *os.File
	buf  []byte
	rest []byte // bytes of an incomplete stereo frame
}

// ReadSome returns whatever whole stereo frames are available (at least
// one), so the end of a transmission is not held back waiting for a full
// 10 ms block.
func (s *fifoSource) ReadSome(p []int16) (int, error) {
	if s.f == nil {
		return 0, audio.ErrClosed
	}
	n := len(p) * 2
	if cap(s.buf) < n {
		s.buf = make([]byte, n)
	}
	b := append(s.buf[:0], s.rest...)
	for {
		k, err := s.f.Read(b[len(b):n])
		b = b[:len(b)+k]
		if err != nil {
			if errors.Is(err, os.ErrClosed) {
				return 0, audio.ErrClosed
			}
			return 0, err
		}
		if len(b) >= 4 {
			break
		}
	}
	whole := len(b) / 4 * 4
	s.rest = append(s.rest[:0], b[whole:]...)
	for i := 0; i < whole/2; i++ {
		p[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return whole / 2, nil
}

func openFIFO(path string) (audio.Source, error) {
	if err := makeFIFO(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &fifoSource{f: f}, nil
}

func (s *fifoSource) Read(p []int16) error {
	if s.f == nil {
		return audio.ErrClosed
	}
	n := len(p) * 2
	if cap(s.buf) < n {
		s.buf = make([]byte, n)
	}
	b := s.buf[:n]
	if _, err := io.ReadFull(s.f, b); err != nil {
		if errors.Is(err, os.ErrClosed) {
			return audio.ErrClosed
		}
		return err
	}
	for i := range p {
		p[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return nil
}

func (s *fifoSource) Close() error {
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}
