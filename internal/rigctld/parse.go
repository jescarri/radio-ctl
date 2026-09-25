package rigctld

import "strings"

// Token limits per PLAN.md §1.5 (upstream rigctl_parse.c): max arg token
// 511 chars, command name 32.
const (
	maxCmdName  = 32
	maxArgToken = 511
)

// erpMode is the Extended Response Protocol state for ONE command only; it
// auto-resets after each line (no persistent ERP state, PLAN.md §1.5).
type erpMode int

const (
	erpOff       erpMode = iota // no prefix: plain records + RPRT/OK-ERR line
	erpNewline                  // '+' : data records keep their newline separators
	erpSemicolon                // ';' : data records joined into a single line
	erpPipe                     // '|' : like ';', alternate join separator
)

// parsedLine is the tokenizer output for one client line.
type parsedLine struct {
	// token is the command token as sent: a short form ("f", "F") or a
	// long name without its leading backslash ("get_freq"). Resolved by
	// the dispatch table, not here.
	token string
	// args are the remaining whitespace-separated tokens (VFO-mode token
	// included when present — handlers decide whether they consume it).
	args []string
	// erp is the per-command ERP mode from a leading punctuation prefix.
	erp erpMode
}

// parseLine splits a client line into an ERP prefix, command token, and arg
// tokens. It reports ok=false when a token exceeds the upstream limits
// (rejected with EINVAL by the caller) — truncation is deliberately NOT
// used because a truncated long name could silently become a different,
// known command.
func parseLine(line string) (parsedLine, bool) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return parsedLine{}, false
	}

	var p parsedLine
	first := fields[0]

	// ERP prefix: a leading punctuation char on the command token enables
	// ERP for that one command only ('+' newline records, ';'/'|' joined).
	switch first[0] {
	case '+':
		p.erp = erpNewline
		first = first[1:]
	case ';':
		p.erp = erpSemicolon
		first = first[1:]
	case '|':
		p.erp = erpPipe
		first = first[1:]
	}
	if first == "" {
		return parsedLine{}, false // bare punctuation: malformed
	}

	// Long name: `\name` (set_/get_ prefixes resolved by the table).
	if first[0] == '\\' {
		name := first[1:]
		if len(name) > maxCmdName {
			return parsedLine{}, false
		}
		p.token = name
	} else {
		// Short form: a single letter (uppercase = set, lowercase = get,
		// e.g. "F" = set_freq). Any other token is a command-name candidate; the dispatcher decides
		// known vs unknown (unknown stays silent per PLAN.md §6, so parsing
		// must not reject it as malformed).
		if len(first) > maxCmdName {
			return parsedLine{}, false
		}
		p.token = first
	}

	for _, a := range fields[1:] {
		if len(a) > maxArgToken {
			return parsedLine{}, false
		}
		p.args = append(p.args, a)
	}
	return p, true
}
