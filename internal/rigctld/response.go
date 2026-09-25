package rigctld

import (
	"fmt"
	"io"
)

// responder shapes one command's reply according to the response mode
// (modern RPRT vs Hamlib 4.x OK/ERR) and the per-command ERP state. Output
// is always LF-terminated (PLAN.md §1.5).
type responder struct {
	w      io.Writer
	legacy bool
	erp    erpMode
	key    string // ERP record key for the current command (e.g. "freq")
}

func newResponder(w io.Writer, legacy bool) *responder {
	return &responder{w: w, legacy: legacy}
}

// setCommand applies the per-command ERP mode and record key before emitting
// a reply; resetCommand restores defaults so ERP state never leaks across
// commands (PLAN.md §1.5: state auto-resets after each command).
func (r *responder) setCommand(m erpMode, key string) {
	r.erp = m
	r.key = key
}

func (r *responder) resetCommand() {
	r.erp = erpOff
	r.key = ""
}

// emitSuccess writes the terminating success line: modern `RPRT 0`, legacy
// `OK`. With ERP, any pending data records are written first in the ERP
// record shape.
func (r *responder) emitSuccess(records []string) error {
	return r.finish(0, records)
}

// emitFailure writes the terminating failure line: modern `RPRT -<code>`,
// legacy `ERR <code>` (no leading minus). Data records are NOT emitted on
// failure — only the terminator.
func (r *responder) emitFailure(code int) error {
	return r.finish(-code, nil)
}

// finish renders the terminator for a result code (0 = success, negative =
// -Hamlib code). records are data lines for get-commands; they appear only
// on success.
func (r *responder) finish(code int, records []string) error {
	var b []byte
	if code == 0 && len(records) > 0 {
		b = append(b, r.renderRecords(records)...)
	}
	switch {
	case code == 0:
		if r.legacy {
			b = append(b, "OK\n"...)
		} else {
			b = append(b, "RPRT 0\n"...)
		}
	default:
		n := -code
		if r.legacy {
			b = append(b, fmt.Sprintf("ERR %d\n", n)...)
		} else {
			b = append(b, fmt.Sprintf("RPRT -%d\n", n)...)
		}
	}
	_, err := r.w.Write(b)
	return err
}

// renderRecords formats data records per the ERP shape (PLAN.md §1.5):
// `Key: value<sep>` per record, then the terminator follows.
//   - erpNewline ('+'): each record is `key: value` on its own line; RPRT
//     terminates on its own line.
//   - erpSemicolon/erpPipe (';'/'|'): records joined into one line with ';',
//     terminated by a single newline before the terminator.
//   - erpOff: plain value lines (no key), each LF-terminated — the
//     get-command shape where value line(s) precede the RPRT line.
func (r *responder) renderRecords(records []string) []byte {
	var b []byte
	switch r.erp {
	case erpNewline:
		for _, rec := range records {
			b = append(b, fmt.Sprintf("%s: %s\n", r.key, rec)...)
		}
	case erpSemicolon, erpPipe:
		for i, rec := range records {
			if i > 0 {
				b = append(b, ';')
			}
			b = append(b, fmt.Sprintf("%s: %s", r.key, rec)...)
		}
		b = append(b, ";\n"...)
	default: // erpOff
		for _, rec := range records {
			b = append(b, fmt.Sprintf("%s\n", rec)...)
		}
	}
	return b
}

// writeHelp dumps the short help block for a line of exactly `?`. No RPRT —
// help is exempt from the response terminator (PLAN.md §1.5).
func (r *responder) writeHelp() {
	r.w.Write([]byte(helpText))
}

const helpText = `IC-910 rigctld (rigctl wire protocol, Hamlib master parity)
Commands (upper=set, lower=get; long names as \name):
  f / F <hz>            get_freq / set_freq
  m / M <mode> [pb]     get_mode / set_mode (LSB USB CW FM; pb -1 = no change)
  p / P 0|1             get_ptt / set_ptt (set gated by rig PTTPolicy)
  d                     get_dcd
  \chk_vfo              handshake probe (bare 0/1, exempt from RPRT/ERP/password)
  \hamlib_version       protocol library version
  \client_version       client protocol version
Other lines: # comment (silent), ? help (this block).
`
