package rig

import "time"

// Transmit safety model
//
// radio-ctl never keys the transmitter unless the operator starts the daemon
// with transmit explicitly enabled. Two independent interlocks enforce this:
//
//  1. Config.AllowTransmit (this package): Session.SetPTT, Session.SendRaw of
//     a PTT/CW frame, and switching VOX on are refused with ERJCTED before
//     any frame is built.
//  2. transport.NoTransmitGuard (the transport): even if a bug built a PTT or
//     CW frame, the link refuses to write it to the serial port. With a
//     hardware keyer, transport.Serial refuses to key the RTS line unless it
//     was opened with HardwarePTT, which radio-ctl sets only together with
//     --allow-transmit.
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

// PTTKeyer drives a hardware PTT line (transport.Serial's RTS ∧ ¬DTR gate).
type PTTKeyer interface {
	SetPTTLine(on bool) error
}

// HardwarePTT reports whether PTT goes through a hardware line.
func (r *Rig) HardwarePTT() bool { return r.keyer != nil }

// setPTTLine keys or unkeys through the hardware line and confirms the change
// by reading CI-V 1C 00 until the radio agrees or r.confirm runs out. A key
// the radio doesn't confirm is dropped again before the error is returned.
func (s *Session) setPTTLine(on bool) error {
	k := s.r.keyer
	if err := k.SetPTTLine(on); err != nil {
		if on {
			_ = k.SetPTTLine(false)
		}
		return errf(EIO, "set_ptt", "hardware PTT: %v", err)
	}
	deadline := time.Now().Add(s.r.confirm)
	for {
		got, err := s.GetPTT()
		if err == nil && got == on {
			return nil
		}
		if time.Now().After(deadline) {
			if on {
				_ = k.SetPTTLine(false)
				s.r.st.update(func(st *state) { st.ptt = false })
			}
			if err != nil {
				return errf(EIO, "set_ptt", "hardware PTT %s not confirmed by the radio: %v", onOff(on), err)
			}
			return errf(EIO, "set_ptt", "hardware PTT %s not confirmed: the radio reports PTT %s", onOff(on), onOff(got))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
