package rig

import (
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// SetMem selects a memory channel (icom_set_mem: C_SET_MEM with the channel
// as 1 BCD byte below 100, 2 bytes from 100). Channels: 1-99 regular,
// 100-105 band edges, 106 call.
func (s *Session) SetMem(v VFO, ch int) error {
	data, err := civ.EncodeMemChannel(ch)
	if err != nil {
		return errf(EINVAL, "set_mem", "channel %d out of range", ch)
	}
	return s.onVFO(v, func(VFO) error {
		if err := s.set("set_mem", civ.C_SET_MEM, civ.SNone, data); err != nil {
			return err
		}
		s.r.st.update(func(st *state) { st.mem = ch })
		s.r.bus.Publish(Event{Kind: EventMemory, Name: "select", Value: ptrF(float64(ch)), Source: "cat"})
		return nil
	})
}

// MemChannel returns the channel last selected through radio-ctl (0 when
// unknown; the IC-910 cannot report it — Hamlib has no get_mem for it).
func (r *Rig) MemChannel() int {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	if r.st.mem < 0 {
		return 0
	}
	return r.st.mem
}

// VFOOp performs a memory/VFO operation (icom_vfo_op). The IC-910 supports
// CPY (A=B), XCHG (swap MAIN/SUB), FROM_VFO (write VFO to the selected
// memory), TO_VFO (memory to VFO) and MCL (clear the selected memory).
func (s *Session) VFOOp(v VFO, op VFOOp) error {
	if op&IC910VFOOps == 0 || op&(op-1) != 0 {
		return errf(EINVAL, "vfo_op", "operation %q not supported by the IC-910", op.String())
	}
	return s.onVFO(v, func(eff VFO) error {
		var err error
		switch op {
		case OpCPY:
			err = s.set("vfo_op", civ.C_SET_VFO, civ.S_VFO_BTOA, nil)
		case OpXCHG:
			err = s.set("vfo_op", civ.C_SET_VFO, civ.S_VFO_XCHG, nil)
		case OpFromVFO:
			err = s.set("vfo_op", civ.C_WR_MEM, civ.SNone, nil)
		case OpToVFO:
			err = s.set("vfo_op", civ.C_MEM2VFO, civ.SNone, nil)
		case OpMCL:
			err = s.set("vfo_op", civ.C_CLR_MEM, civ.SNone, nil)
		}
		if err != nil {
			return err
		}
		if op == OpXCHG {
			s.r.st.swapBands()
		}
		s.r.bus.Publish(Event{Kind: EventMemory, Name: op.String(), VFO: eff.String(), Source: "cat"})
		return nil
	})
}

// Scan starts or stops scanning (icom_scan). The IC-910 supports memory scan
// only: MEM enters memory mode and starts the scan, STOP stops it.
func (s *Session) Scan(v VFO, op ScanOp, ch int) error {
	switch op {
	case ScanStop:
		return s.set("scan", civ.C_CTL_SCAN, civ.S_SCAN_STOP, nil)
	case ScanMem:
		return s.onVFO(v, func(VFO) error {
			if err := s.SetVFO(VFOMem); err != nil {
				return err
			}
			return s.set("scan", civ.C_CTL_SCAN, civ.S_SCAN_START_MEM, nil)
		})
	}
	return errf(EINVAL, "scan", "scan %q not supported by the IC-910", op.String())
}

// WriteMemory stores the current VFO contents into channel ch: select the
// channel, then FROM_VFO (C_WR_MEM). The operator's VFO stays selected.
func (s *Session) WriteMemory(v VFO, ch int) error {
	if ch < MemFirst || ch > CallChan {
		return errf(EINVAL, "write_memory", "channel %d out of range 1-106", ch)
	}
	return s.onVFO(v, func(VFO) error {
		if err := s.SetMem(VFOCurr, ch); err != nil {
			return err
		}
		return s.VFOOp(VFOCurr, OpFromVFO)
	})
}

// ClearMemory erases channel ch (select + MCL). The caller is responsible for
// confirmation; the radio refuses to clear the channel it is operating on.
func (s *Session) ClearMemory(v VFO, ch int) error {
	if ch < MemFirst || ch > MemLast {
		return errf(EINVAL, "clear_memory", "only channels 1-99 can be cleared")
	}
	return s.onVFO(v, func(VFO) error {
		if err := s.SetMem(VFOCurr, ch); err != nil {
			return err
		}
		return s.VFOOp(VFOCurr, OpMCL)
	})
}

// RecallMemory copies channel ch into the VFO (select + TO_VFO).
func (s *Session) RecallMemory(v VFO, ch int) error {
	if ch < MemFirst || ch > CallChan {
		return errf(EINVAL, "recall_memory", "channel %d out of range 1-106", ch)
	}
	return s.onVFO(v, func(VFO) error {
		if err := s.SetMem(VFOCurr, ch); err != nil {
			return err
		}
		return s.VFOOp(VFOCurr, OpToVFO)
	})
}
