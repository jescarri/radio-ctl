package rig

import "fmt"

// PTTDecision is the outcome of a PTTPolicy check.
type PTTDecision struct {
	Allow  bool   // True when live PTT keying may proceed.
	Reason string // Human-readable justification (shown to callers on block).
}

// PTTPolicy gates SetPTT so callers can forbid live PTT keying. The design
// contract (DESIGN.md) requires PTT methods to consult a policy gate; the
// default for tests is allow against FakeRig, and a Block policy must be
// honored by Rig.SetPTT without touching the wire or the state cache.
type PTTPolicy interface {
	Decide(on bool) PTTDecision
}

// StaticPTTPolicy is an Allow/Block policy with a fixed reason — the enum
// form of the gate. Use PTTAllow / PTTBlock for the common cases, or a
// custom Reason when blocking (e.g. "live PTT requires maintainer approval").
type StaticPTTPolicy struct {
	Allow  bool
	Reason string
}

// Decide implements PTTPolicy.
func (p StaticPTTPolicy) Decide(on bool) PTTDecision {
	if p.Allow {
		return PTTDecision{Allow: true, Reason: "allowed"}
	}
	reason := p.Reason
	if reason == "" {
		reason = "live PTT blocked by policy"
	}
	return PTTDecision{Allow: false, Reason: reason}
}

// PTTAllow is the default gate: allow live PTT (used for FakeRig tests).
var PTTAllow = StaticPTTPolicy{Allow: true, Reason: "allowed"}

// PTTBlock blocks live PTT with a generic reason.
var PTTBlock = StaticPTTPolicy{Allow: false, Reason: "live PTT blocked by policy"}

// ErrPTTBlocked is returned by SetPTT when the active PTTPolicy forbids it.
// The wrapped error carries the policy's reason.
type ErrPTTBlocked struct {
	Reason string
}

func (e *ErrPTTBlocked) Error() string {
	return fmt.Sprintf("rig: PTT blocked by policy: %s", e.Reason)
}
