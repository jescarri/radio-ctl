// Package rigctld implements the Hamlib rigctld network protocol for the
// IC-910 as a native Go server. It is a port of upstream tests/rigctld.c +
// tests/rigctl_parse.c (Hamlib master), reproducing their observable
// behaviour byte for byte: the stream parser (single-letter and \long
// commands, arguments read as whitespace-separated tokens across lines), the
// Extended Response Protocol, the `RPRT` framing rules (set commands and
// failures get `RPRT n`; successful get commands print only their values),
// the handshake (\chk_vfo, \dump_state), VFO mode (-o), the password gate,
// and the per-command error codes Hamlib's icom backend returns for this rig.
//
// Deliberate deviations are listed in docs/COMMANDS.md ("rigctld parity").
package rigctld

import (
	"log/slog"
	"strconv"
)

// Defaults (upstream rigctld: -t 4532, 128 clients).
const (
	DefaultPort       = 4532
	DefaultMaxClients = 128
)

// Version strings reported by \hamlib_version and \dump_state. The "Hamlib
// 4.6.2" prefix keeps clients that parse the version string working.
const (
	HamlibVersion = "Hamlib 4.6.2 (radio-ctl 0.2.0 IC-910 rigctld)"
	copyright     = "Copyright (C) 2000-2012 Stephane Fillod\nCopyright (C) 2000-2003 Frank Singleton\nThis is free software; see the source for copying conditions.  There is NO\nwarranty; not even for MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE."
)

// Config holds the listener configuration.
type Config struct {
	// ListenAddr is host:port; empty listens on all interfaces, DefaultPort.
	ListenAddr string
	// MaxClients caps concurrent connections (default 128).
	MaxClients int
	// VFOMode is rigctld -o/--vfo: every rig command takes a VFO token.
	VFOMode bool
	// Password, when non-empty, enables the \password gate (rigctld -A). The
	// client sends the MD5 hex digest of this secret.
	Password string
	// Logger receives unknown commands and connection events.
	Logger *slog.Logger
	// OnHalt is called by \halt (upstream exits the daemon). Nil ignores it.
	OnHalt func()
	// DevicePath and Baud are reported by \get_conf.
	DevicePath string
	Baud       int
}

func (c Config) withDefaults() Config {
	if c.MaxClients <= 0 {
		c.MaxClients = DefaultMaxClients
	}
	if c.ListenAddr == "" {
		c.ListenAddr = ":" + strconv.Itoa(DefaultPort)
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.DiscardHandler)
	}
	return c
}

// Port details reported by \get_conf (the link itself is configured by the
// daemon, not by rigctld clients).
func (c Config) devicePath() string { return c.DevicePath }
func (c Config) baud() int {
	if c.Baud == 0 {
		return 19200
	}
	return c.Baud
}
