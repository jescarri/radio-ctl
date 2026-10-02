package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rigctlclient"
)

const version = "rigctl-golang 0.2.0 (radio-ctl)"

type options struct {
	endpoint string
	timeout  time.Duration
	vfoMode  bool
	quiet    bool
	help     bool
	showVer  bool
	stdin    bool
}

// parseOptions reads rigctl-style options up to the first command token.
// Model/speed/CI-V options are accepted for rigctl compatibility and ignored:
// the daemon owns the radio link.
func parseOptions(args []string) (options, []string, error) {
	o := options{endpoint: "localhost:4532", timeout: 5 * time.Second}
	value := func(i int, a string) (string, error) {
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(k, "--") {
			return v, nil
		}
		if i+1 >= len(args) {
			return "", fmt.Errorf("%s requires an argument", a)
		}
		return args[i+1], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, hasEq := strings.Cut(a, "=")
		switch name {
		case "-h", "--help":
			o.help = true
		case "-V", "--version":
			o.showVer = true
		case "-q", "--quiet":
			o.quiet = true
		case "-o", "--vfo":
			o.vfoMode = true
		case "-":
			o.stdin = true
		case "-r", "--rig-file", "-m", "--model", "-s", "--serial-speed", "-c", "--civaddr", "--timeout":
			v, err := value(i, a)
			if err != nil {
				return o, nil, err
			}
			if !hasEq {
				i++
			}
			switch name {
			case "-r", "--rig-file":
				o.endpoint = v
			case "--timeout":
				ms, err := strconv.Atoi(v)
				if err != nil || ms <= 0 {
					return o, nil, fmt.Errorf("bad --timeout %q", v)
				}
				o.timeout = time.Duration(ms) * time.Millisecond
			}
		case "-v", "--verbose":
		default:
			return o, args[i:], nil
		}
	}
	return o, nil, nil
}

// Run is the CLI entry point; it returns the process exit code.
func Run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	o, tokens, err := parseOptions(args)
	if err != nil {
		fmt.Fprintln(stderr, "rigctl-golang:", err)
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
	var lines []string
	if o.stdin {
		sc := bufio.NewScanner(stdin)
		var all []string
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			all = append(all, strings.Fields(l)...)
		}
		tokens = append(tokens, all...)
	}
	if len(tokens) == 0 {
		fmt.Fprintln(stderr, "rigctl-golang: no command given (see --help)")
		return 2
	}
	if lines, err = splitCommands(tokens, o.vfoMode); err != nil {
		fmt.Fprintln(stderr, "rigctl-golang:", err)
		return 2
	}
	c, err := rigctlclient.Dial(o.endpoint, o.timeout)
	if err != nil {
		fmt.Fprintf(stderr, "rigctl-golang: connect %s: %v\n", o.endpoint, err)
		return 1
	}
	defer c.Close()
	c.VFOMode = o.vfoMode

	exit := 0
	for _, l := range lines {
		rep, err := c.Do(l)
		if err != nil {
			if errors.Is(err, rigctlclient.ErrUnknown) {
				fmt.Fprintln(stderr, "rigctl-golang:", err)
				exit = 2
				continue
			}
			fmt.Fprintf(stderr, "rigctl-golang: %s: %v\n", l, err)
			return 1
		}
		for _, v := range rep.Values {
			fmt.Fprintln(stdout, v)
		}
		if rep.Code != 0 {
			if !o.quiet {
				fmt.Fprintln(stderr, rep.Err())
			}
			exit = 1
		}
	}
	return exit
}

const helpText = `Usage: rigctl-golang [OPTION]... [COMMAND...] [-]

Send rigctl COMMANDs to a rigctld endpoint (radio-ctl or Hamlib rigctld) and
print the results like rigctl does.

Options:
  -r, --rig-file=HOST:PORT  rigctld endpoint (default localhost:4532)
  -o, --vfo                 the daemon runs in VFO mode (rigctld -o): give a
                            VFO name after each command
      --timeout=MS          per-command timeout (default 5000)
  -q, --quiet               do not print error messages
  -                         also read commands from standard input
  -h, --help                show this help
  -V, --version             show the version
  -m, -s, -c                accepted for rigctl compatibility, ignored

Commands use rigctl syntax: single letters (upper case sets, lower case gets)
or long names, e.g.

  rigctl-golang f m                      frequency and mode
  rigctl-golang F 145500000 M USB        set_mode passband defaults to 0 (normal)
  rigctl-golang l STRENGTH u TSQL        S-meter (dB rel. S9), tone squelch
  rigctl-golang \dump_caps               capabilities
  rigctl-golang M ?                      list valid modes

Exit status: 0 success, 1 a command failed, 2 usage error.
`

func main() {
	os.Exit(Run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}
