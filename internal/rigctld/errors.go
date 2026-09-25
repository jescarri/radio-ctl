package rigctld

import (
	"errors"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Hamlib error codes used on the wire (PLAN.md §1.5 table; full set 1–22).
const (
	RIG_EINVAL    = 1  // Invalid argument / range
	RIG_ENIMPL    = 4  // Not implemented
	RIG_EPROTO    = 8  // Protocol error (NAK, short readback)
	RIG_ERJCTED   = 9  // Rejected by policy (PTT gate)
	RIG_ESECURITY = 19 // Password failure
	RIG_EACCESS   = 22 // Access denied (lock mode)
)

// errCode maps a Go error returned by rig.Command to its Hamlib wire code.
// nil → 0 (RIG_OK). The mapping follows docs/COMMANDS.md:
//
//	*rig.ErrPTTBlocked            → 9  ERJCTED  (policy rejection, highest priority)
//	rig.ErrNotImplemented         → 4  ENIMPL   (no CI-V equivalent on IC-910)
//	NAK / short readback          → 8  EPROTO   (rig answered the wrong way)
//	range / invalid argument      → 1  EINVAL   (including parse-level rejections)
//
// Precedence: PTT-blocked is checked first so a blocked SetPTT never degrades
// to a transport code, then ENIMPL, then NAK/readback, defaulting to EINVAL.
func errCode(err error) int {
	if err == nil {
		return 0
	}
	var ptt *rig.ErrPTTBlocked
	if errors.As(err, &ptt) {
		return RIG_ERJCTED
	}
	if _, ok := err.(errSecurity); ok {
		return RIG_ESECURITY
	}
	if _, ok := err.(errAccess); ok {
		return RIG_EACCESS
	}
	if errors.Is(err, rig.ErrNotImplemented) {
		return RIG_ENIMPL
	}
	msg := err.Error()
	if strings.Contains(msg, "NAK") || strings.Contains(msg, "readback") {
		return RIG_EPROTO
	}
	return RIG_EINVAL
}
