// Command rigctl-golang is a rigctl-compatible command-line client for a
// rigctld endpoint (radio-ctl or upstream Hamlib rigctld). It accepts the same
// command tokens as rigctl — single letters (upper = set, lower = get) or long
// names — and prints plain values like rigctl does.
package main

import (
	"fmt"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctld"
)

// defaultArgs fills trailing arguments rigctl users habitually omit; rigctld
// would otherwise wait for them and swallow the next command as an argument.
var defaultArgs = map[string][]string{
	"set_mode":            {"", "0"}, // passband 0 = normal
	"set_split_mode":      {"", "0"},
	"set_split_freq_mode": {"", "", "0"},
	"scan":                {"", "0"}, // channel
	"set_ant":             {"", "0"}, // option
	"get_ant":             {"0"},     // current antenna
}

// splitCommands groups a flat argument list into rigctld command lines using
// each command's argument count from the protocol table.
func splitCommands(tokens []string, vfoMode bool) ([]string, error) {
	var out []string
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		info, ok := rigctld.Lookup(tok)
		if !ok {
			return nil, fmt.Errorf("unknown command %q", tok)
		}
		need := info.InArgs
		if vfoMode && !info.NoVFO {
			need++
		}
		def := defaultArgs[info.Name]
		if vfoMode {
			def = nil
		}
		args := []string{}
		j := i + 1
		for ; j < len(tokens) && len(args) < need; j++ {
			// Optional numeric arguments are taken only when numeric, so
			// "M USB f" means set_mode USB 0, then get_freq.
			if k := len(args); k < len(def) && def[k] != "" && !isNumber(tokens[j]) {
				break
			}
			args = append(args, tokens[j])
		}
		for len(args) < need && len(args) < len(def) && def[len(args)] != "" {
			args = append(args, def[len(args)])
		}
		// A lone "?" lists the valid values (e.g. "M ?").
		if len(args) < need && !(len(args) >= 1 && args[0] == "?") {
			return nil, fmt.Errorf("%s needs %d argument(s) (%s)", info.Name, need, strings.Join(info.Args[:info.InArgs], ", "))
		}
		out = append(out, strings.TrimSpace(tok+" "+strings.Join(args, " ")))
		i = j
	}
	return out, nil
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' || s[0] == '+' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' {
			return false
		}
	}
	return true
}
