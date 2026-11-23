package rig

import (
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// --- VFO selection and targeting ------------------------------------------

// CurrentVFO returns the VFO last selected through CAT (VFOCurr when radio-ctl
// has not selected one yet — the IC-910 cannot report it).
func (r *Rig) CurrentVFO() VFO { return r.st.currentVFO() }

// SetVFO selects a VFO, like Hamlib ic9700_set_vfo (the IC-910's set_vfo):
// A/B select the VFO in the current band, Main/Sub select the band, MainA etc.
// do both, MEM enters memory mode. In satellite mode A/B are translated to
// Main/Sub and B is a silent no-op, as upstream.
func (s *Session) SetVFO(v VFO) error { return s.selectVFO(v, true) }

// selectVFO selects v; announce publishes the change. onVFO's temporary
// select-and-restore swaps are not announced: they undo themselves within one
// operation, and announcing them made the console's MAIN/SUB marker flap on
// every tracker update.
func (s *Session) selectVFO(v VFO, announce bool) error {
	if v == VFOCurr || v == VFORX {
		return nil
	}
	v, err := s.resolve(v)
	if err != nil {
		return err
	}
	sel := func(sub byte) error { return s.set("set_vfo", civ.C_SET_VFO, int(sub), nil) }
	switch v {
	case VFOA:
		err = sel(civ.S_VFO_A)
	case VFOB:
		err = sel(civ.S_VFO_B)
	case VFOMain, VFOMainA, VFOMainB:
		if err = sel(civ.S_VFO_MAIN); err == nil && v != VFOMain {
			if v == VFOMainA {
				err = sel(civ.S_VFO_A)
			} else {
				err = sel(civ.S_VFO_B)
			}
		}
	case VFOSub, VFOSubA, VFOSubB:
		if err = sel(civ.S_VFO_SUB); err == nil && v != VFOSub {
			if v == VFOSubA {
				err = sel(civ.S_VFO_A)
			} else {
				err = sel(civ.S_VFO_B)
			}
		}
	case VFOMem:
		err = s.set("set_vfo", civ.C_SET_MEM, civ.SNone, nil)
	default:
		return errf(EINVAL, "set_vfo", "VFO %q not supported by the IC-910", v.String())
	}
	if err != nil {
		return err
	}
	s.r.st.setCurrent(v)
	if announce {
		s.r.bus.Publish(Event{Kind: EventVFO, VFO: s.r.st.key(v), Text: v.String(), Source: "cat"})
	}
	return nil
}

// fixup resolves symbolic VFOs. In Hamlib mode it is vfo_fixup for a rig
// with both A/B and Main/Sub VFOs (VFO_HAS_MAIN_SUB_A_B_ONLY): A and Main
// become VFO A, B and Sub become VFO B, TX follows split/satmode. SetVFO then
// turns A/B back into Main/Sub while satellite mode is on (ic9700_set_vfo).
func (s *Session) fixup(v VFO) VFO {
	switch v {
	case VFOOther:
		return otherVFO(s.r.st.currentVFO())
	case VFOTX:
		return s.txVFO()
	}
	if !s.hamlibVFO {
		return v
	}
	switch v {
	case VFONone:
		return VFOA
	case VFOA, VFOMain:
		return VFOA
	case VFOB, VFOSub:
		return VFOB
	}
	return v
}

func otherVFO(v VFO) VFO {
	switch v {
	case VFOA:
		return VFOB
	case VFOB:
		return VFOA
	case VFOSub, VFOSubA, VFOSubB:
		return VFOMain
	}
	return VFOSub
}

// txVFO is the VFO a split transmission uses: SUB in satellite mode (Hamlib
// icom_set_split_freq), else the TX VFO given to set_split_vfo, else the
// "other" VFO.
func (s *Session) txVFO() VFO {
	if s.r.st.satmodeCached() {
		return VFOSub
	}
	s.r.st.mu.RLock()
	tx := s.r.st.txVFO
	s.r.st.mu.RUnlock()
	if tx != VFONone && tx != VFOCurr && tx != VFOTX {
		return tx
	}
	return otherVFO(s.r.st.currentVFO())
}

// resolve applies fixup and then the satellite-mode translation of
// ic9700_set_vfo (A -> Main, B -> Sub; other A/B forms are invalid).
func (s *Session) resolve(v VFO) (VFO, error) {
	v = s.fixup(v)
	if s.r.st.satmodeCached() {
		switch v {
		case VFOMain, VFOSub, VFOCurr, VFOMem:
		case VFOA:
			v = VFOMain
		case VFOB:
			v = VFOSub
		default:
			return v, errf(EINVAL, "set_vfo", "%s not selectable in satellite mode", v)
		}
	}
	return v, nil
}

// onVFO runs fn with v selected, the way rig.c does it for a rig without
// targetable VFOs: when v is not the current VFO, select it, run fn, and
// select the previous VFO again. When the current VFO is unknown there is
// nothing to restore and v stays selected.
func (s *Session) onVFO(v VFO, fn func(eff VFO) error) error {
	if v != VFOCurr && v != VFONone {
		var err error
		if v, err = s.resolve(v); err != nil {
			return err
		}
	}
	cur := s.r.st.currentVFO()
	if v == VFOCurr || v == VFONone || v == cur {
		return fn(cur)
	}
	// With a known current VFO the swap is undone below, so it is quiet;
	// otherwise v stays selected and that is announced.
	restore := cur != VFOCurr
	if err := s.selectVFO(v, !restore); err != nil {
		return err
	}
	err := fn(v)
	if restore {
		if rerr := s.selectVFO(cur, false); err == nil {
			err = rerr
		}
	}
	return err
}

// --- frequency --------------------------------------------------------------

// GetFreq reads the frequency of v (icom_get_freq, C_RD_FREQ 0x03).
func (s *Session) GetFreq(v VFO) (uint64, error) {
	var hz uint64
	err := s.onVFO(v, func(eff VFO) error {
		p, err := s.query("get_freq", civ.C_RD_FREQ, civ.SNone, 5)
		if err != nil {
			return err
		}
		hz = civ.FromBCD(p[:5])
		s.r.st.setFreq(eff, hz)
		return nil
	})
	return hz, err
}

// SetFreq sets the frequency of v (icom_set_freq, C_SET_FREQ 0x05, 5 BCD
// bytes). The radio NAKs frequencies outside its bands.
func (s *Session) SetFreq(v VFO, hz uint64) error {
	data, err := civ.EncodeFreq(hz)
	if err != nil {
		return errf(EINVAL, "set_freq", "%d Hz out of range", hz)
	}
	return s.onVFO(v, func(eff VFO) error {
		err := s.set("set_freq", civ.C_SET_FREQ, civ.SNone, data)
		if CodeOf(err) == ERJCTED {
			err = s.retryAcrossBands(hz, data, err)
		}
		if err != nil {
			return err
		}
		s.r.st.setFreq(eff, hz)
		s.r.bus.Publish(Event{Kind: EventFreq, VFO: s.r.st.key(eff), Hz: hz, Source: "cat"})
		return nil
	})
}

// retryAcrossBands is icom_set_freq's recovery for rigs with two receivers on
// different bands: the IC-910 refuses a frequency on the band the other
// receiver occupies, so when the requested frequency changes band
// (icom_band_changing: floor(f/1e8) differs) MAIN and SUB are exchanged and
// the frequency is set again; if that fails too, the exchange is undone.
func (s *Session) retryAcrossBands(hz uint64, data []byte, orig error) error {
	p, err := s.query("set_freq", civ.C_RD_FREQ, civ.SNone, 5)
	if err != nil || civ.FromBCD(p[:5])/100_000_000 == hz/100_000_000 {
		return orig
	}
	if err := s.set("set_freq", civ.C_SET_VFO, civ.S_VFO_XCHG, nil); err != nil {
		return orig
	}
	if err := s.set("set_freq", civ.C_SET_FREQ, civ.SNone, data); err != nil {
		_ = s.set("set_freq", civ.C_SET_VFO, civ.S_VFO_XCHG, nil)
		return err
	}
	s.r.st.swapBands()
	s.r.bus.Publish(Event{Kind: EventVFO, VFO: s.r.st.key(VFOCurr), Text: "XCHG", Source: "cat"})
	return nil
}

// --- mode -------------------------------------------------------------------

// GetMode reads mode and passband of v (icom_get_mode, C_RD_MODE 0x04).
func (s *Session) GetMode(v VFO) (Mode, int, error) {
	m, w := ModeNone, 0
	err := s.onVFO(v, func(eff VFO) error {
		var err error
		m, w, err = s.readMode(eff)
		return err
	})
	return m, w, err
}

func (s *Session) readMode(eff VFO) (Mode, int, error) {
	p, err := s.query("get_mode", civ.C_RD_MODE, civ.SNone, 1)
	if err != nil {
		return ModeNone, 0, err
	}
	m := civ.DecodeMode(p[0], s.r.quirk)
	filter := byte(0)
	if len(p) > 1 {
		filter = p[1]
	}
	w := widthForFilter(m, filter)
	s.r.st.setMode(eff, m, w)
	return m, w, nil
}

// wireMode reports whether m is a mode byte the IC-910 accepts.
func (r *Rig) wireMode(m Mode) bool {
	switch m {
	case civ.ModeLSB, civ.ModeUSB, civ.ModeCW, civ.ModeFM:
		return true
	case civ.ModeRTTY:
		return r.quirk
	}
	return false
}

// SetMode sets the mode and passband of v following rig_set_mode +
// icom_set_mode:
//   - width PassbandNormal (0) omits the filter byte (radio default filter);
//   - width PassbandNoChange (-1) keeps the current filter, and is a no-op
//     when the mode is already m;
//   - m == ModeNone keeps the current mode and only changes the width;
//   - while transmitting the request is silently ignored, like upstream.
func (s *Session) SetMode(v VFO, m Mode, width int) error {
	if s.r.st.pttCached() {
		return nil
	}
	return s.onVFO(v, func(eff VFO) error {
		var curM Mode = ModeNone
		curW := 0
		if m == ModeNone || width == PassbandNoChange {
			var err error
			if curM, curW, err = s.readMode(eff); err != nil {
				return err
			}
			if m == ModeNone {
				m = curM
			}
			if width == PassbandNoChange && m == curM {
				return nil
			}
		}
		if !s.r.wireMode(m) {
			return errf(EINVAL, "set_mode", "mode %q not supported by the IC-910", ModeName(m))
		}
		var data []byte
		switch {
		case width == PassbandNoChange:
			if curW != 0 && curW < PassbandNormalFor(curM) {
				data = []byte{civ.PD_NARROW_2}
			} else {
				data = []byte{1}
			}
		default:
			if f := filterForWidth(m, width); f != 0 {
				data = []byte{f}
			}
		}
		if err := s.set("set_mode", civ.C_SET_MODE, int(civ.EncodeMode(m, s.r.quirk)), data); err != nil {
			return err
		}
		w := PassbandNormalFor(m)
		if len(data) == 1 {
			w = widthForFilter(m, data[0])
		}
		s.r.st.setMode(eff, m, w)
		s.r.bus.Publish(Event{Kind: EventMode, VFO: s.r.st.key(eff), Mode: ModeName(m), Width: w, Source: "cat"})
		return nil
	})
}

// --- PTT / DCD ----------------------------------------------------------------

// GetPTT reads the transmit state (icom_get_ptt, C_CTL_PTT 0x1C 00 query).
func (s *Session) GetPTT() (bool, error) {
	p, err := s.query("get_ptt", civ.C_CTL_PTT, civ.S_PTT, 1)
	if err != nil {
		return false, err
	}
	on := p[0] == 1
	s.r.st.update(func(st *state) { st.ptt = on })
	return on, nil
}

// SetPTT keys or unkeys the transmitter, over CI-V or, with a PTTKeyer,
// through the hardware line (confirmed by a CI-V read-back). Unless the daemon was started with
// transmit explicitly enabled it is refused before anything reaches the wire
// (and the transport's NoTransmitGuard refuses it again independently).
func (s *Session) SetPTT(on bool) error {
	if !s.r.allowTX {
		return errf(ERJCTED, "set_ptt", "transmit is disabled on this daemon (start with --allow-transmit to enable)")
	}
	if g := s.r.pttGate.Load(); g != nil {
		if err := (*g)(on); err != nil {
			return err
		}
	}
	if s.r.keyer != nil {
		if err := s.setPTTLine(on); err != nil {
			return err
		}
	} else {
		b := byte(0)
		if on {
			b = 1
		}
		if err := s.set("set_ptt", civ.C_CTL_PTT, civ.S_PTT, []byte{b}); err != nil {
			return err
		}
	}
	s.r.st.update(func(st *state) { st.ptt = on })
	s.r.bus.Publish(Event{Kind: EventPTT, On: ptrB(on), Source: "cat"})
	return nil
}

// GetDCD reads the squelch condition (icom_get_dcd, C_RD_SQSM 0x15 01).
func (s *Session) GetDCD() (bool, error) {
	p, err := s.query("get_dcd", civ.C_RD_SQSM, civ.S_METER_SQL, 1)
	if err != nil {
		return false, err
	}
	open := p[0] == 1
	changed := false
	s.r.st.update(func(st *state) { changed = st.dcd != open; st.dcd = open })
	if changed {
		s.r.bus.Publish(Event{Kind: EventDCD, On: ptrB(open), Source: "radio"})
	}
	return open, nil
}

// TransceiverID reads the CI-V address the radio reports (C_RD_TRXID 19 00).
func (s *Session) TransceiverID() (byte, error) {
	p, err := s.query("get_trx_id", civ.C_RD_TRXID, 0x00, 1)
	if err != nil {
		return 0, err
	}
	return p[0], nil
}

// SendRaw sends a raw CI-V frame (rigctld send_cmd) and returns the complete
// reply frame. The transport guards still apply, so a raw PTT or CW frame is
// refused unless transmit is enabled.
func (s *Session) SendRaw(frame []byte) ([]byte, error) {
	if len(frame) < civ.ACKFrmLen || frame[0] != civ.PR || frame[len(frame)-1] != civ.FI {
		return nil, errf(EINVAL, "send_cmd", "not a CI-V frame")
	}
	if !s.r.allowTX && civ.IsTransmitFrame(frame) {
		return nil, errf(ERJCTED, "send_cmd", "transmit is disabled on this daemon")
	}
	if g := s.r.pttGate.Load(); g != nil && civ.IsTransmitFrame(frame) {
		on := !(civ.IsPTTWrite(frame) && frame[6] == 0)
		if err := (*g)(on); err != nil {
			return nil, err
		}
	}
	rep, err := s.r.tr.Transceive(frame)
	if err != nil {
		return nil, wireErr("send_cmd", err)
	}
	cmd := byte(civ.NAK)
	if rep.ACK {
		cmd = civ.ACK
	}
	if rep.Payload != nil {
		cmd = frame[4]
	}
	out := []byte{civ.PR, civ.PR, frame[3], frame[2], cmd}
	out = append(out, rep.Payload...)
	return append(out, civ.FI), nil
}

func (st *state) satmodeCached() bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.satmode
}

func (st *state) pttCached() bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.ptt
}
