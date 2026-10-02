package rigctld

// CommandInfo describes a rigctld command for clients (rigctl-golang,
// rigctl-live) that need to frame requests and interpret ERP records.
type CommandInfo struct {
	Cmd     byte
	Name    string   // long name, e.g. "get_freq"
	Args    []string // argument names in order (ERP record keys)
	InArgs  int      // number of input arguments the parser reads
	OutArgs bool     // true when the command prints values (ARG_OUT)
	NoVFO   bool     // the VFO token is never read for this command
	Line    bool     // the first argument is the rest of the line
}

// Lookup resolves a command token as a client would type it: a single
// character ("f", "F", "_") or a long name with or without the backslash
// ("get_freq", "\get_freq").
func Lookup(token string) (CommandInfo, bool) {
	var e *cmdEntry
	switch {
	case len(token) > 1 && token[0] == '\\':
		e = findCmd(parseArg(token[1:]))
	case len(token) == 1:
		e = findCmd(token[0])
	default:
		e = findCmd(parseArg(token))
	}
	if e == nil {
		return CommandInfo{}, false
	}
	info := CommandInfo{Cmd: e.cmd, Name: e.name, OutArgs: e.flags&argOut != 0,
		NoVFO: e.flags&argNoVFO != 0, Line: e.flags&argInLine != 0}
	for _, a := range e.arg {
		if a != "" {
			info.Args = append(info.Args, a)
		}
	}
	for i, f := range []int{argIn1, argIn2, argIn3} {
		if e.flags&f != 0 && e.arg[i] != "" {
			info.InArgs++
		}
	}
	return info, true
}

// ErrorString is Hamlib rigerror() for a (positive) error code.
func ErrorString(code int) string {
	if code < 0 {
		code = -code
	}
	if code < len(rigErrors) {
		return rigErrors[code]
	}
	return "Unknown error"
}
