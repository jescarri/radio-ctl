// Package ax25 encodes and decodes AX.25 v2.2 frames as exchanged with
// Direwolf over AGW (no flags, no FCS, no bit stuffing: those belong to the
// modem). Reference: AX.25 Link Access Protocol v2.2 (TAPR), §3 and §4.
//
// Only modulo-8 control fields are decoded; modulo-128 (SABME sessions) is
// recognised but its N(S)/N(R) are not split out.
package ax25

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Address is one AX.25 address: a callsign of up to six characters and an
// SSID 0–15. H is the "has been repeated" bit for digipeaters and the
// command/response bit for source and destination.
type Address struct {
	Call string
	SSID int
	H    bool
}

// String is CALL or CALL-SSID (no "*").
func (a Address) String() string {
	if a.SSID == 0 {
		return a.Call
	}
	return a.Call + "-" + strconv.Itoa(a.SSID)
}

// ParseAddress parses CALL[-SSID][*]; the trailing "*" sets H.
func ParseAddress(s string) (Address, error) {
	var a Address
	if strings.HasSuffix(s, "*") {
		a.H = true
		s = strings.TrimSuffix(s, "*")
	}
	s = strings.ToUpper(strings.TrimSpace(s))
	call, ssid, has := strings.Cut(s, "-")
	if call == "" || len(call) > 6 {
		return a, fmt.Errorf("ax25: bad callsign %q", s)
	}
	for _, c := range call {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return a, fmt.Errorf("ax25: bad callsign %q", s)
		}
	}
	a.Call = call
	if has {
		n, err := strconv.Atoi(ssid)
		if err != nil || n < 0 || n > 15 {
			return a, fmt.Errorf("ax25: bad SSID in %q", s)
		}
		a.SSID = n
	}
	return a, nil
}

// Frame types (control field).
type Kind string

const (
	KindI     Kind = "I"
	KindRR    Kind = "RR"
	KindRNR   Kind = "RNR"
	KindREJ   Kind = "REJ"
	KindSREJ  Kind = "SREJ"
	KindSABM  Kind = "SABM"
	KindSABME Kind = "SABME"
	KindDISC  Kind = "DISC"
	KindDM    Kind = "DM"
	KindUA    Kind = "UA"
	KindFRMR  Kind = "FRMR"
	KindUI    Kind = "UI"
	KindXID   Kind = "XID"
	KindTEST  Kind = "TEST"
	KindU     Kind = "U?"
)

// Common values.
const (
	ControlUI = 0x03
	PIDNoL3   = 0xF0 // no layer 3 (APRS, plain text)
)

// Frame is a decoded AX.25 frame.
type Frame struct {
	Dst, Src Address
	Path     []Address // digipeaters, in order
	Control  byte
	PID      byte // valid for I and UI frames (HasPID)
	Info     []byte
}

// MaxDigis is the AX.25 limit on the digipeater path.
const MaxDigis = 8

// ErrShort is returned for truncated frames.
var ErrShort = errors.New("ax25: frame too short")

// Decode parses a raw frame (addresses, control, [PID], info).
func Decode(b []byte) (*Frame, error) {
	f := &Frame{}
	var addrs []Address
	i := 0
	for {
		if len(b) < i+7 {
			return nil, ErrShort
		}
		a, last, err := decodeAddr(b[i : i+7])
		if err != nil {
			return nil, err
		}
		addrs = append(addrs, a)
		i += 7
		if last {
			break
		}
		if len(addrs) > 2+MaxDigis {
			return nil, errors.New("ax25: too many addresses")
		}
	}
	if len(addrs) < 2 {
		return nil, ErrShort
	}
	f.Dst, f.Src, f.Path = addrs[0], addrs[1], addrs[2:]
	if len(b) <= i {
		return nil, ErrShort
	}
	f.Control = b[i]
	i++
	if f.HasPID() {
		if len(b) <= i {
			return nil, ErrShort
		}
		f.PID = b[i]
		i++
	}
	f.Info = append([]byte(nil), b[i:]...)
	return f, nil
}

func decodeAddr(b []byte) (Address, bool, error) {
	var sb strings.Builder
	for k := 0; k < 6; k++ {
		if b[k]&1 != 0 {
			return Address{}, false, errors.New("ax25: address extension bit inside callsign")
		}
		c := b[k] >> 1
		if c == ' ' {
			continue
		}
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return Address{}, false, fmt.Errorf("ax25: bad callsign byte %#x", b[k])
		}
		sb.WriteByte(c)
	}
	if sb.Len() == 0 {
		return Address{}, false, errors.New("ax25: empty callsign")
	}
	s := b[6]
	return Address{Call: sb.String(), SSID: int(s>>1) & 0x0f, H: s&0x80 != 0}, s&1 != 0, nil
}

// Encode serializes f. Callsigns are upper-cased and validated.
func (f *Frame) Encode() ([]byte, error) {
	addrs := append([]Address{f.Dst, f.Src}, f.Path...)
	if len(f.Path) > MaxDigis {
		return nil, errors.New("ax25: too many digipeaters")
	}
	out := make([]byte, 0, 7*len(addrs)+2+len(f.Info))
	for i, a := range addrs {
		a2, err := ParseAddress(a.String())
		if err != nil {
			return nil, err
		}
		for k := 0; k < 6; k++ {
			c := byte(' ')
			if k < len(a2.Call) {
				c = a2.Call[k]
			}
			out = append(out, c<<1)
		}
		s := byte(0x60) | byte(a.SSID&0x0f)<<1
		if a.H {
			s |= 0x80
		}
		if i == len(addrs)-1 {
			s |= 1
		}
		out = append(out, s)
	}
	out = append(out, f.Control)
	if f.HasPID() {
		out = append(out, f.PID)
	}
	return append(out, f.Info...), nil
}

// HasPID reports whether the control field is followed by a PID (I and UI).
func (f *Frame) HasPID() bool { return f.Control&1 == 0 || f.Control&^0x10 == ControlUI }

// Kind classifies the control field (modulo 8).
func (f *Frame) Kind() Kind {
	c := f.Control
	switch {
	case c&1 == 0:
		return KindI
	case c&3 == 1:
		switch c & 0x0c {
		case 0x00:
			return KindRR
		case 0x04:
			return KindRNR
		case 0x08:
			return KindREJ
		default:
			return KindSREJ
		}
	}
	switch c &^ 0x10 {
	case 0x2f:
		return KindSABM
	case 0x6f:
		return KindSABME
	case 0x43:
		return KindDISC
	case 0x0f:
		return KindDM
	case 0x63:
		return KindUA
	case 0x87:
		return KindFRMR
	case 0x03:
		return KindUI
	case 0xaf:
		return KindXID
	case 0xe3:
		return KindTEST
	}
	return KindU
}

// IsUI reports an unnumbered-information frame (APRS).
func (f *Frame) IsUI() bool { return f.Kind() == KindUI }

// NR, NS and PF are the modulo-8 sequence numbers and poll/final bit.
func (f *Frame) NR() int  { return int(f.Control>>5) & 7 }
func (f *Frame) NS() int  { return int(f.Control>>1) & 7 }
func (f *Frame) PF() bool { return f.Control&0x10 != 0 }

// Command reports the command/response bits (v2: dst C=1, src C=0 is a command).
func (f *Frame) Command() bool { return f.Dst.H && !f.Src.H }

// Header is the TNC2 monitor header: SRC>DST,DIGI1,DIGI2*
// The "*" marks the last digipeater that has repeated the frame.
func (f *Frame) Header() string {
	var sb strings.Builder
	sb.WriteString(f.Src.String())
	sb.WriteByte('>')
	sb.WriteString(f.Dst.String())
	last := -1
	for i, d := range f.Path {
		if d.H {
			last = i
		}
	}
	for i, d := range f.Path {
		sb.WriteByte(',')
		sb.WriteString(d.String())
		if i == last {
			sb.WriteByte('*')
		}
	}
	return sb.String()
}

// String is the TNC2 monitor format: header ":" info for UI frames, and a
// bracketed control description for everything else, e.g.
// "N0CALL>W1AW <I R2 S5 P>:hello".
func (f *Frame) String() string {
	if f.IsUI() {
		return f.Header() + ":" + string(f.Info)
	}
	return f.Header() + " <" + f.ControlString() + ">" + func() string {
		if len(f.Info) > 0 {
			return ":" + string(f.Info)
		}
		return ""
	}()
}

// ControlString describes the control field ("I R2 S5 P", "SABM P", "RR R3").
func (f *Frame) ControlString() string {
	k := f.Kind()
	s := string(k)
	switch k {
	case KindI:
		s += fmt.Sprintf(" R%d S%d", f.NR(), f.NS())
	case KindRR, KindRNR, KindREJ, KindSREJ:
		s += fmt.Sprintf(" R%d", f.NR())
	}
	if f.PF() {
		if f.Command() {
			s += " P"
		} else {
			s += " F"
		}
	}
	return s
}

// ParseTNC2 parses "SRC>DST,PATH:info" into a UI frame (used for sending
// APRS packets and in tests).
func ParseTNC2(s string) (*Frame, error) {
	head, info, ok := strings.Cut(s, ":")
	if !ok {
		return nil, errors.New("ax25: missing ':' in TNC2 line")
	}
	src, rest, ok := strings.Cut(head, ">")
	if !ok {
		return nil, errors.New("ax25: missing '>' in TNC2 line")
	}
	f := &Frame{Control: ControlUI, PID: PIDNoL3, Info: []byte(info)}
	var err error
	if f.Src, err = ParseAddress(src); err != nil {
		return nil, err
	}
	parts := strings.Split(rest, ",")
	if f.Dst, err = ParseAddress(parts[0]); err != nil {
		return nil, err
	}
	for _, p := range parts[1:] {
		a, err := ParseAddress(p)
		if err != nil {
			return nil, err
		}
		f.Path = append(f.Path, a)
	}
	// "*" on a digi means it and every one before it have repeated.
	for i := len(f.Path) - 1; i >= 0; i-- {
		if f.Path[i].H {
			for j := 0; j < i; j++ {
				f.Path[j].H = true
			}
			break
		}
	}
	if len(f.Path) > MaxDigis {
		return nil, errors.New("ax25: too many digipeaters")
	}
	return f, nil
}
