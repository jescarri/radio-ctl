package transport

import "gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"

// ReadOnlyGuard refuses every frame that is not a payload-less query
// (civ.IsReadOnlyFrame). With it installed the radio's state can be observed
// but never changed.
func ReadOnlyGuard(frame []byte) error {
	if civ.IsReadOnlyFrame(frame) {
		return nil
	}
	return &BlockedError{Frame: append([]byte(nil), frame...), Reason: "read-only mode"}
}

// NoTransmitGuard refuses frames that can put the radio on the air: PTT writes
// and CW sends (civ.IsTransmitFrame). It is the hard transmit interlock and is
// installed unless the operator explicitly enables transmit.
func NoTransmitGuard(frame []byte) error {
	if civ.IsTransmitFrame(frame) {
		return &BlockedError{Frame: append([]byte(nil), frame...), Reason: "transmit interlock (PTT/CW disabled)"}
	}
	return nil
}

// Chain combines guards; the first refusal wins. Nil guards are skipped.
func Chain(guards ...Guard) Guard {
	return func(frame []byte) error {
		for _, g := range guards {
			if g == nil {
				continue
			}
			if err := g(frame); err != nil {
				return err
			}
		}
		return nil
	}
}
