package rig

// Transmit safety model
//
// radio-ctl never keys the transmitter unless the operator starts the daemon
// with transmit explicitly enabled. Two independent interlocks enforce this:
//
//  1. Config.AllowTransmit (this package): Session.SetPTT, Session.SendRaw of
//     a PTT/CW frame, and switching VOX on are refused with ERJCTED before
//     any frame is built.
//  2. transport.NoTransmitGuard (the transport): even if a bug built a PTT or
//     CW frame, the link refuses to write it to the serial port.
//
// Reading the PTT state (C_CTL_PTT 0x1C 00 with no data) is always allowed:
// it is a query and cannot key the radio.

// PTTInterlock is consulted by Session.SetPTT before any frame is built (a
// third interlock, installed by the TX arbiter, internal/txarb). It runs with
// the operation lock held and must not call back into the Rig. A non-nil
// error refuses the change.
type PTTInterlock func(on bool) error

// SetPTTInterlock installs (or, with nil, removes) the PTT interlock.
func (r *Rig) SetPTTInterlock(fn PTTInterlock) {
	if fn == nil {
		r.pttGate.Store(nil)
		return
	}
	r.pttGate.Store(&fn)
}

// PTTCached is the last known transmit state (no I/O).
func (r *Rig) PTTCached() bool {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.ptt
}
