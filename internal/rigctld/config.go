// Package rigctld implements the rigctld wire protocol (Hamlib master parity)
// as a native Go TCP listener. It is the Phase 2 engine of docs/PLAN.md §1.5:
// line framing, tokenizer/dispatcher over rig.Command, ERP, RPRT/OK-ERR
// response shaping, and Hamlib error-code mapping. Surfaces dispatch into the
// shared rig.Command interface — never into *rig.Rig directly.
package rigctld

import (
	"log"
	"strconv"
)

// Defaults per PLAN.md §1.5 (upstream rigctld: -t/--port 4532, max 128
// clients, dual-stack TCP).
const (
	DefaultPort       = 4532
	DefaultMaxClients = 128
)

// Config holds the rigctld listener configuration.
type Config struct {
	// Port is the TCP port to listen on (default 4532). Ignored when
	// ListenAddr is set (ListenAddr already includes the port).
	Port int

	// ListenAddr overrides the full listen address (host:port), e.g.
	// "127.0.0.1:4532". Empty means dual-stack on Port ("tcp", ":4532").
	ListenAddr string

	// LegacyResponses switches output to Hamlib 4.x `OK` / `ERR <code>`
	// instead of the modern `RPRT <code>` (PLAN.md §6 decision: modern is
	// the default; this flag serves old clients).
	LegacyResponses bool

	// PasswordMode enables the `\password <md5>` handshake gate. The
	// handler lands with the full command table; the field is here so the
	// Config surface is final.
	PasswordMode bool

	// PasswordMD5 is the expected MD5 digest when PasswordMode is on.
	PasswordMD5 []byte

	// MaxClients caps concurrent connections; beyond the cap new clients
	// are rejected with a clean close (upstream: max 128).
	MaxClients int
}

// applyDefaults fills zero-valued fields with upstream defaults and returns
// the effective config. It does not mutate the receiver's caller-visible
// semantics beyond filling gaps.
func (c Config) applyDefaults() Config {
	if c.Port <= 0 {
		c.Port = DefaultPort
	}
	if c.MaxClients <= 0 {
		c.MaxClients = DefaultMaxClients
	}
	return c
}

// listenerAddr resolves the effective "host:port" for net.Listen.
func (c Config) listenerAddr() string {
	if c.ListenAddr != "" {
		return c.ListenAddr
	}
	return ":" + strconv.Itoa(c.Port)
}

// stderrLogger is the server-level logger: unknown commands and rejected
// clients are logged here (PLAN.md §6: silent on the wire, visible to ops).
func stderrLogger() *log.Logger {
	return log.New(log.Writer(), "rigctld: ", 0)
}
