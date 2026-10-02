package rig

import (
	"errors"
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// Code is a Hamlib error code (include/hamlib/rig.h enum rig_errcode_e). The
// rigctld surface prints it as `RPRT -<code>`; the HTTP API reports its name.
type Code int

// Hamlib error codes.
const (
	OK          Code = 0
	EINVAL      Code = 1  // invalid parameter
	ECONF       Code = 2  // invalid configuration
	ENOMEM      Code = 3  // out of memory
	ENIMPL      Code = 4  // function not implemented
	ETIMEOUT    Code = 5  // communication timed out
	EIO         Code = 6  // IO error
	EINTERNAL   Code = 7  // internal error
	EPROTO      Code = 8  // protocol error
	ERJCTED     Code = 9  // command rejected by the rig
	ETRUNC      Code = 10 // argument truncated
	ENAVAIL     Code = 11 // function not available
	ENTARGET    Code = 12 // VFO not targetable
	BUSERROR    Code = 13 // error talking on the bus
	BUSBUSY     Code = 14 // collision on the bus
	EARG        Code = 15 // NULL argument
	EVFO        Code = 16 // invalid VFO
	EDOM        Code = 17 // argument out of domain
	EDEPRECATED Code = 18 // function deprecated
	ESECURITY   Code = 19 // security error (password)
	EPOWER      Code = 20 // rig not powered on
	ELIMIT      Code = 21 // limit exceeded
	EACCESS     Code = 22 // access denied
)

var codeNames = map[Code]string{
	OK: "OK", EINVAL: "EINVAL", ECONF: "ECONF", ENOMEM: "ENOMEM", ENIMPL: "ENIMPL",
	ETIMEOUT: "ETIMEOUT", EIO: "EIO", EINTERNAL: "EINTERNAL", EPROTO: "EPROTO",
	ERJCTED: "ERJCTED", ETRUNC: "ETRUNC", ENAVAIL: "ENAVAIL", ENTARGET: "ENTARGET",
	BUSERROR: "BUSERROR", BUSBUSY: "BUSBUSY", EARG: "EARG", EVFO: "EVFO", EDOM: "EDOM",
	EDEPRECATED: "EDEPRECATED", ESECURITY: "ESECURITY", EPOWER: "EPOWER",
	ELIMIT: "ELIMIT", EACCESS: "EACCESS",
}

func (c Code) String() string {
	if n, ok := codeNames[c]; ok {
		return n
	}
	return fmt.Sprintf("E%d", int(c))
}

// Error is a rig operation failure carrying its Hamlib code.
type Error struct {
	Code Code
	Op   string
	Msg  string
	Err  error
}

func (e *Error) Error() string {
	s := "rig: " + e.Op + ": " + e.Code.String()
	if e.Msg != "" {
		s += ": " + e.Msg
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

func errf(code Code, op, format string, a ...any) error {
	return &Error{Code: code, Op: op, Msg: fmt.Sprintf(format, a...)}
}

// ErrNotAvailable is the answer for features the IC-910 does not have
// (Hamlib -RIG_ENAVAIL, which rig.c returns when the backend lacks a call).
func ErrNotAvailable(op string) error { return &Error{Code: ENAVAIL, Op: op} }

// CodeOf maps any error from this package or the transport to its Hamlib
// code. nil maps to OK.
func CodeOf(err error) Code {
	if err == nil {
		return OK
	}
	var re *Error
	if errors.As(err, &re) {
		return re.Code
	}
	var be *transport.BlockedError
	switch {
	case errors.As(err, &be):
		return ERJCTED
	case errors.Is(err, transport.ErrTimeout):
		return ETIMEOUT
	case errors.Is(err, transport.ErrCollision):
		return BUSBUSY
	}
	return EIO
}

// wireErr wraps a transport failure for op.
func wireErr(op string, err error) error {
	return &Error{Code: CodeOf(err), Op: op, Err: err}
}
