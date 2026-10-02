package rigctld

import (
	"bufio"
	"errors"
	"strings"
)

// Limits from rigctl_parse.c: MAXNAMSIZ 32 (command names are read with
// "%31s") and MAXARGSZ 511 (arguments are read with "%510s").
const (
	maxName = 31
	maxArg  = 510
)

var errEOF = errors.New("rigctld: client closed")

// stream emulates the stdio calls rigctl_parse makes on the socket: fgetc,
// fscanf("%Ns") and fgets. Upstream is not line oriented — a command's
// arguments are simply the next whitespace-separated tokens, wherever they
// are — and this reader reproduces that.
type stream struct {
	br *bufio.Reader
}

func (s *stream) getc() (byte, error) {
	b, err := s.br.ReadByte()
	if err != nil {
		return 0, errEOF
	}
	return b, nil
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r'
}

// token is fscanf("%Ns"): skip leading whitespace, read up to max
// non-whitespace bytes, leave the delimiter unread.
func (s *stream) token(max int) (string, error) {
	var b byte
	var err error
	for {
		if b, err = s.getc(); err != nil {
			return "", err
		}
		if !isSpace(b) {
			break
		}
	}
	out := []byte{b}
	for len(out) < max {
		c, err := s.br.ReadByte()
		if err != nil {
			break
		}
		if isSpace(c) {
			_ = s.br.UnreadByte()
			break
		}
		out = append(out, c)
	}
	return string(out), nil
}

// line is fgets(buf, 511): read through the next newline (inclusive) or 510
// bytes.
func (s *stream) line() (string, error) {
	var out []byte
	for len(out) < maxArg {
		c, err := s.br.ReadByte()
		if err != nil {
			if len(out) == 0 {
				return "", errEOF
			}
			break
		}
		out = append(out, c)
		if c == '\n' {
			break
		}
	}
	return string(out), nil
}

// discardLine drops input up to and including the next newline.
func (s *stream) discardLine() {
	for {
		c, err := s.br.ReadByte()
		if err != nil || c == '\n' || c == '\r' {
			return
		}
	}
}

// ispunct matches C ispunct for ASCII.
func ispunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// stripQuotes is rigctl_parse strip_quotes: remove one leading and one
// trailing double quote.
func stripQuotes(s string) string {
	s = strings.TrimPrefix(s, "\"")
	return strings.TrimSuffix(s, "\"")
}
