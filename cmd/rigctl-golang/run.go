package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// version is the client identity reported by --version / \client_version.
const version = "rigctl-golang 0.1.0 (radio-ctl)"

// options holds the parsed rigctl command-line options.
type options struct {
	endpoint string
	model    string
	baud     string
	civAddr  string
	timeout  time.Duration
	verbose  int
	quiet    bool
	help     bool
	showVer  bool
	stdin    bool
}

func defaultOptions() options {
	return options{endpoint: "localhost:4532", timeout: 5 * time.Second}
}

// arity returns the number of arguments a command consumes (upstream rigctl
// cmd_args). Variable-arity commands return the minimum; run() then greedily
// consumes up to maxArgs. A nil map entry means "unknown to the client" and is
// sent with zero args (the server rejects with EINVAL if it needs more).
var arity = map[string][2]int{ // [min, max]
	"f": {0, 0}, "F": {1, 1},
	"m": {0, 0}, "M": {1, 2},
	"v": {0, 0}, "V": {0, 1},
	"j": {0, 0}, "J": {1, 1},
	"z": {0, 0}, "Z": {1, 1},
	"s": {0, 0}, "S": {1, 2},
	"i": {0, 0}, "I": {1, 1},
	"x": {0, 0}, "X": {1, 2},
	"a": {0, 0}, "A": {1, 1},
	"n": {0, 0}, "N": {1, 1},
	"l": {1, 1}, "L": {2, 2},
	"u": {1, 1}, "U": {2, 2},
	"g": {1, 2}, "G": {1, 1},
	"r": {0, 0}, "R": {1, 1},
	"o": {0, 0}, "O": {1, 1},
	"c": {0, 0}, "C": {1, 1},
	"d": {0, 0}, "D": {1, 1},
	"e": {0, 0}, "E": {1, 1},
	"h": {0, 0}, "H": {1, 2},
	"y": {0, 0}, "Y": {1, 1},
	"b": {1, 8},
	"t": {1, 1}, "T": {1, 1}, // dcd / ptt (parity: T = set_ptt)
	"*": {0, 0},
}

// longNameArity maps long command names to their [min,max] arg counts.
var longNameArity = map[string][2]int{
	"get_freq": {0, 0}, "set_freq": {1, 1},
	"get_mode": {0, 0}, "set_mode": {1, 2},
	"get_vfo": {0, 0}, "set_vfo": {0, 1},
	"get_rit": {0, 0}, "set_rit": {1, 1},
	"get_xit": {0, 0}, "set_xit": {1, 1},
	"get_split_vfo": {0, 0}, "set_split_vfo": {1, 2},
	"get_split_freq": {0, 0}, "set_split_freq": {1, 1},
	"get_split_mode": {0, 0}, "set_split_mode": {1, 2},
	"get_trn": {0, 0}, "set_trn": {1, 1},
	"get_ts": {0, 0}, "set_ts": {1, 1},
	"get_level": {1, 1}, "set_level": {2, 2},
	"get_func": {1, 1}, "set_func": {2, 2},
	"scan": {1, 2}, "vfo_op": {1, 1},
	"get_rptr_shift": {0, 0}, "set_rptr_shift": {1, 1},
	"get_rptr_offs": {0, 0}, "set_rptr_offs": {1, 1},
	"get_ctcss_tone": {0, 0}, "set_ctcss_tone": {1, 1},
	"get_dcs_code": {0, 0}, "set_dcs_code": {1, 1},
	"get_mem": {0, 0}, "set_mem": {1, 1},
	"get_channel": {0, 0}, "set_channel": {1, 2},
	"get_ant": {0, 0}, "set_ant": {1, 1},
	"send_morse": {1, 8},
	"get_dcd": {0, 0}, "set_ptt": {1, 1},
	"reset": {0, 0},
}

// argCount returns [min,max] for a command token (short or long).
func argCount(tok string) [2]int {
	if a, ok := arity[tok]; ok {
		return a
	}
	if a, ok := longNameArity[tok]; ok {
		return a
	}
	return [2]int{0, 0} // unknown: send bare; server decides.
}

// parseOptions splits args into options and the command token list. It stops at
// the first non-option token (command start), matching upstream rigctl.
func parseOptions(args []string) (options, []string, error) {
	o := defaultOptions()
	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			o.help = true
			i++
		case a == "-V" || a == "--version":
			o.showVer = true
			i++
		case a == "-q" || a == "--quiet":
			o.quiet = true
			i++
		case a == "-v" || a == "--verbose":
			o.verbose++
			i++
		case a == "-":
			o.stdin = true
			i++
		case a == "-r" || a == "--rig-file":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires an argument", a)
			}
			o.endpoint = args[i+1]
			i += 2
		case strings.HasPrefix(a, "--rig-file="):
			o.endpoint = strings.TrimPrefix(a, "--rig-file=")
			i++
		case a == "-m" || a == "--model":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires an argument", a)
			}
			o.model = args[i+1]
			i += 2
		case strings.HasPrefix(a, "--model="):
			o.model = strings.TrimPrefix(a, "--model=")
			i++
		case a == "-s" || a == "--serial-speed":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires an argument", a)
			}
			o.baud = args[i+1]
			i += 2
		case a == "-c" || a == "--civaddr":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires an argument", a)
			}
			o.civAddr = args[i+1]
			i += 2
		case a == "--timeout":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s requires an argument", a)
			}
			ms, err := strconv.Atoi(args[i+1])
			if err != nil {
				return o, nil, fmt.Errorf("bad --timeout %q", args[i+1])
			}
			o.timeout = time.Duration(ms) * time.Millisecond
			i += 2
		default:
			// First non-option token begins the command list.
			return o, args[i:], nil
		}
	}
	return o, nil, nil
}

// Run executes the CLI: parses options, connects, sends each command, and writes
// responses to stdout. It returns a process exit code (0 on success). This is
// the testable core; main() just forwards os.Args.
func Run(args []string, stdout io.Writer) int {
	o, cmds, err := parseOptions(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rigctl: "+err.Error())
		return 2
	}
	if o.help {
		fmt.Fprint(stdout, helpText)
		return 0
	}
	if o.showVer {
		fmt.Fprintln(stdout, version)
		return 0
	}
	if len(cmds) == 0 && !o.stdin {
		fmt.Fprintln(os.Stderr, "rigctl: no command given (see --help)")
		return 2
	}

	c, err := Dial(o.endpoint, o.timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rigctl: connect %s: %v\n", o.endpoint, err)
		return 1
	}
	defer c.Close()

	exit := 0
	for _, cmd := range splitCommands(cmds) {
		lines, serr := c.Send(cmd.line, o.timeout)
		if serr != nil && len(lines) == 0 {
			fmt.Fprintf(os.Stderr, "rigctl: %s: %v\n", cmd.line, serr)
			exit = 1
			continue
		}
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
		if failed(lines) && !o.quiet {
			exit = 1
		}
	}
	return exit
}

// failed reports whether the final response line indicates an error (RPRT <0 or
// ERR). OK / RPRT 0 are success.
func failed(lines []string) bool {
	if len(lines) == 0 {
		return false
	}
	last := lines[len(lines)-1]
	if last == "ERR" {
		return true
	}
	if strings.HasPrefix(last, "RPRT ") {
		code, err := strconv.Atoi(strings.TrimPrefix(last, "RPRT "))
		if err != nil {
			return false
		}
		return code < 0
	}
	return false
}

// command is one parsed CLI command (token + args).
type command struct {
	line string
}

// splitCommands groups the flat token list into commands using the arity table.
func splitCommands(tokens []string) []command {
	var out []command
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		pair := argCount(tok)
		min, max := pair[0], pair[1]
		parts := []string{tok}
		// Greedily consume up to `max` args while tokens remain and are not
		// themselves a known command token (so "F 145 M USB" splits correctly).
		for j := i + 1; j < len(tokens) && len(parts)-1 < max; j++ {
			if isCommandToken(tokens[j]) {
				break
			}
			parts = append(parts, tokens[j])
			i = j
		}
		if len(parts)-1 < min {
			// Not enough args: send what we have; the server will reject.
		}
		out = append(out, command{line: strings.Join(parts, " ")})
		i++
	}
	return out
}

// isCommandToken reports whether a token is itself a known command (used to stop
// greedy arg consumption at the next command boundary).
func isCommandToken(tok string) bool {
	if _, ok := arity[tok]; ok {
		return true
	}
	if _, ok := longNameArity[tok]; ok {
		return true
	}
	return false
}

const helpText = `Usage: rigctl-golang [OPTION]... [-m ID] [-r ENDPOINT] [-s BAUD] [COMMAND...|-]

Send COMMANDs to a radio transceiver via the radio-ctl rigctld endpoint.

Options:
  -r, --rig-file=ENDPOINT   TCP endpoint host:port (default localhost:4532)
  -m, --model=ID            radio model number (informational; server is IC-910)
  -s, --serial-speed=BAUD   serial speed (ignored for TCP endpoints)
  -c, --civaddr=ID          CI-V address (informational)
      --timeout=MS          per-command timeout in milliseconds (default 5000)
  -v, --verbose             verbose mode (cumulative)
  -q, --quiet               suppress error reporting
  -                         read commands from standard input
  -h, --help                display this help and exit
  -V, --version             output version information and exit

Examples:
  rigctl-golang -r localhost:4532 f
  rigctl-golang F 145000000 M USB
  rigctl-golang set_freq 435000000 get_mode
`
