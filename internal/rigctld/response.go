package rigctld

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// call is the context of one command execution: the parsed arguments, the
// per-connection ERP state, the held rig session and the output buffer.
type call struct {
	srv  *Server
	conn *conn
	e    *cmdEntry
	vfo  rig.VFO
	a1   string // arguments; empty strings when absent (upstream passes "")
	a2   string
	a3   string
	s    *rig.Session
	out  *bytes.Buffer
}

// ext reports whether the Extended Response Protocol is active for this
// command (the `(interactive && !prompt && ext_resp)` condition upstream).
func (c *call) ext() bool { return c.conn.ext }

// sep is the record separator (resp_sep).
func (c *call) sep() byte { return c.conn.sep }

// label prints "<name>: " in ERP mode, like
// `if (... ext_resp) fprintf(fout, "%s: ", cmd->argN)`.
func (c *call) label(name string) {
	if c.ext() {
		c.out.WriteString(name)
		c.out.WriteString(": ")
	}
}

// field prints one value followed by the record separator.
func (c *call) field(name, value string) {
	c.label(name)
	c.out.WriteString(value)
	c.out.WriteByte(c.sep())
}

func (c *call) printf(format string, a ...any) { fmt.Fprintf(c.out, format, a...) }

// rc converts a rig error into the negative Hamlib return code.
func rc(err error) int { return -int(rig.CodeOf(err)) }

const (
	rOK        = 0
	rEINVAL    = -int(rig.EINVAL)
	rECONF     = -int(rig.ECONF)
	rENIMPL    = -int(rig.ENIMPL)
	rEPROTO    = -int(rig.EPROTO)
	rENAVAIL   = -int(rig.ENAVAIL)
	rEDEPREC   = -int(rig.EDEPRECATED)
	rESECURITY = -int(rig.ESECURITY)
)

// --- number formatting identical to the C printf formats upstream uses ------

// fmtG is C "%g" (6 significant digits, trailing zeros removed).
func fmtG(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// fmtF is C "%f".
func fmtF(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }

// sprintfFreq is Hamlib sprintf_freq ("2.3000 kHz", "600.0 Hz", …).
func sprintfFreq(hz float64) string {
	a := math.Abs(hz)
	switch {
	case a >= 1e9:
		return strconv.FormatFloat(hz/1e9, 'f', 10, 64) + " GHz"
	case a >= 1e6:
		return strconv.FormatFloat(hz/1e6, 'f', 7, 64) + " MHz"
	case a >= 1e3:
		return strconv.FormatFloat(hz/1e3, 'f', 4, 64) + " kHz"
	}
	return strconv.FormatFloat(hz, 'f', 1, 64) + " Hz"
}

// parseFreq is rigctl_parse_double with RIGCTL_DECIMAL_DOT_OR_COMMA: a
// decimal number with '.' or ',' as the decimal separator (netrigctl sends
// "145000000.000000").
func parseFreq(s string) (float64, bool) {
	s = strings.Replace(s, ",", ".", 1)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// scanInt is sscanf("%d"): an optional sign and leading digits; trailing
// garbage is ignored, no digits is a failure.
func scanInt(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	j := i
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == i {
		return 0, false
	}
	v, err := strconv.Atoi(s[:j])
	if err != nil {
		return 0, false
	}
	return v, true
}

// scanUint is sscanf("%u"/"%lu").
func scanUint(s string) (uint64, bool) {
	v, ok := scanInt(s)
	if !ok {
		return 0, false
	}
	return uint64(v), true
}

// parseFloat is rigctl_parse_float.
func parseFloat(s string) (float32, bool) {
	v, ok := parseFreq(s)
	return float32(v), ok
}
