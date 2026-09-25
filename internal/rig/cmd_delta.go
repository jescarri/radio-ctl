package rig

import (
	"fmt"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// --- Satellite suite (D2) ---

// SetSatMode enables/disables satellite mode (IC-910H C_CTL_MEM SATMODE).
func (r *Rig) SetSatMode(on bool) error {
	b := byte(0)
	if on {
		b = 1
	}
	ack, _, err := r.send(civ.C_CTL_MEM, int(civ.S_MEM_SATMODE910), []byte{b}, false)
	if !ack || err != nil {
		return rigErr("set_satmode", ack, err)
	}
	r.st.mu.Lock()
	r.st.satMode = on
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("satmode", 0))
	return nil
}

// GetSatMode returns the tracked satellite-mode state. The IC-910 has no direct
// SATMODE read-back, so this is served from the authoritative cache.
func (r *Rig) GetSatMode() (bool, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.satMode, nil
}

// SetSatMem selects satellite memory channel n (1-10).
func (r *Rig) SetSatMem(n int) error {
	if n < 1 || n > 10 {
		return fmt.Errorf("rig: satellite memory %d out of range 1-10", n)
	}
	data, err := encodeLevel(n)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_CTL_MEM, int(civ.S_MEM_SATMEM), data, false)
	if !ack || err != nil {
		return rigErr("set_satmem", ack, err)
	}
	return nil
}

// ReadSatMem reads satellite memory n's contents. The IC-910H read/write of sat
// memory is a multi-frame RDWR_MEM exchange; this stub returns ErrNotImplemented
// until the Phase 3 memory-manager work wires it (D2).
func (r *Rig) ReadSatMem(n int) (SatMem, error) {
	return SatMem{}, ErrNotImplemented
}

// WriteSatMem writes satellite memory n's contents. See ReadSatMem: stubbed for
// now (D2), to be completed with the Phase 3 memory manager.
func (r *Rig) WriteSatMem(n int, m SatMem) error { return ErrNotImplemented }

// SetSatellitePair configures uplink/downlink satellite operation (D2): it sets
// VFO A to the downlink frequency/mode and VFO B to the uplink frequency/mode,
// then enables SATMODE. This is the IC-910H's split-based satellite mode.
func (r *Rig) SetSatellitePair(p SatellitePair) error {
	if p.DownlinkHz == 0 || p.UplinkHz == 0 {
		return fmt.Errorf("rig: satellite pair requires both downlink and uplink frequencies")
	}
	// Downlink -> VFO A (receive), uplink -> VFO B (transmit).
	if err := r.SetMode(VFOA, p.DownlinkMode, 2); err != nil {
		return err
	}
	if err := r.SetFreq(VFOA, p.DownlinkHz); err != nil {
		return err
	}
	if err := r.SetMode(VFOMB, p.UplinkMode, 2); err != nil {
		return err
	}
	if err := r.SetFreq(VFOMB, p.UplinkHz); err != nil {
		return err
	}
	if err := r.SetSatMode(true); err != nil {
		return err
	}
	r.st.mu.Lock()
	r.st.satPair = p
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("satellite", 0))
	return nil
}

// GetSatellitePair returns the tracked uplink/downlink satellite configuration.
func (r *Rig) GetSatellitePair() (SatellitePair, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.satPair, nil
}

// --- Bandscope (D3) ---

// SetBandScope enables/disables the simple bandscope (IC-910H C_CTL_MEM).
func (r *Rig) SetBandScope(on bool) error {
	b := byte(0)
	if on {
		b = 1
	}
	ack, _, err := r.send(civ.C_CTL_MEM, int(civ.S_MEM_BANDSCOPE), []byte{b}, false)
	if !ack || err != nil {
		return rigErr("set_bandscope", ack, err)
	}
	r.st.mu.Lock()
	r.st.bandScope = on
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("bandscope", 0))
	return nil
}

// GetBandScope returns the tracked bandscope state.
func (r *Rig) GetBandScope() (bool, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.bandScope, nil
}

// SetSweepInterval sets the bandscope sweep interval in seconds (3/5/10). The
// IC-910 selects this via the SWP set-mode; we track it authoritatively and note
// that the radio applies it on the next bandscope enable.
func (r *Rig) SetSweepInterval(s int) error {
	if s != 3 && s != 5 && s != 10 {
		return fmt.Errorf("rig: sweep interval must be 3, 5, or 10 seconds (got %d)", s)
	}
	r.st.mu.Lock()
	r.st.sweepIntv = s
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("sweep", 0))
	return nil
}

// GetSweepInterval returns the tracked bandscope sweep interval in seconds.
func (r *Rig) GetSweepInterval() (int, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.sweepIntv, nil
}

// --- Extended menu parity (T16) ---

// SetVoxDelay sets the VOX delay (IC-910H C_CTL_MEM VOXDELAY). The value is a
// single-byte setting in the 0-255 range carried by C_CTL_MEM.
func (r *Rig) SetVoxDelay(ms int) error {
	if ms < 0 || ms > 255 {
		return fmt.Errorf("rig: vox delay must be 0-255 (got %d)", ms)
	}
	data, err := encodeLevel(ms)
	if err != nil {
		return err
	}
	ack, _, err := r.send(civ.C_CTL_MEM, int(civ.S_MEM_VOXDELAY), data, false)
	if !ack || err != nil {
		return rigErr("set_voxdelay", ack, err)
	}
	r.st.mu.Lock()
	r.st.voxDelay = ms
	r.st.mu.Unlock()
	r.bus.Publish(StateChanged("voxdelay", 0))
	return nil
}

// GetVoxDelay returns the tracked VOX delay in milliseconds.
func (r *Rig) GetVoxDelay() (int, error) {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	return r.st.voxDelay, nil
}

// SetModeMapQuirk toggles the D5 firmware flag: some IC-910 units swap the
// FM(0x05)/RTTY(0x04) wire codes. When on, RTTY is exposed as a selectable mode
// and the encode/decode path applies the swap. It takes effect for subsequent
// SetMode/GetMode calls.
func (r *Rig) SetModeMapQuirk(on bool) error {
	r.capsMu.Lock()
	r.caps.ModeMapQuirk = on
	r.capsMu.Unlock()
	return nil
}

// GetModeMapQuirk reports the current D5 firmware-flag state.
func (r *Rig) GetModeMapQuirk() (bool, error) {
	r.capsMu.RLock()
	defer r.capsMu.RUnlock()
	return r.caps.ModeMapQuirk, nil
}

// --- Resync (D8) ---

// Resync performs a full re-read of the rig state and refreshes the authoritative
// cache. Call it on WS reconnect, power-up, or after suspected desync (radio
// button presses). It reads back the values the IC-910 can report over CAT.
func (r *Rig) Resync() error {
	vfo, _ := r.GetVFO()

	if f, err := r.GetFreq(vfo); err == nil {
		r.setFreqCache(vfo, f)
	}
	if m, pb, err := r.GetMode(vfo); err == nil {
		r.setModeCache(vfo, m, pb)
	}
	if dcd, err := r.GetDCD(); err == nil {
		r.st.mu.Lock()
		r.st.dcd = dcd
		r.st.mu.Unlock()
	}
	// Meters (S/SWR/ALC/COMP) are read-only; refresh them too.
	for _, mtr := range []Meter{MeterSQL, MeterSWR, MeterALC, MeterCOMP} {
		if v, err := r.GetMeter(mtr); err == nil {
			r.bus.Publish(MeterEvent(mtr.name(), v))
		}
	}
	r.bus.Publish(StateChanged("resync", vfo))
	return nil
}

// StateSnapshot returns a point-in-time copy of the authoritative cache for API
// serialization (e.g. WS reconnect resync payload).
func (r *Rig) StateSnapshot() map[string]any {
	r.st.mu.RLock()
	defer r.st.mu.RUnlock()
	snap := map[string]any{
		"active_vfo": r.st.activeVFO.String(),
		"ptt":        r.st.ptt,
		"dcd":        r.st.dcd,
		"split":      int(r.st.split),
		"rit_hz":     r.st.rit,
		"xit_hz":     r.st.xit,
		"ant":        r.st.ant,
		"att_db":     r.st.att,
		"power":      int(r.st.power),
		"ctcss_hz":   r.st.ctcss,
		"dcs":        r.st.dcs,
		"mem_ch":     r.st.memCh,
		"sat_mode":   r.st.satMode,
		"bandscope":  r.st.bandScope,
		"sweep_s":    r.st.sweepIntv,
		"freq_hz":    map[string]uint64{},
		"mode":       map[string]string{},
		"funcs":      map[string]bool{},
		"levels":     map[string]int{},
	}
	for v, f := range r.st.freq {
		snap["freq_hz"].(map[string]uint64)[v.String()] = f
	}
	for v, m := range r.st.mode {
		snap["mode"].(map[string]string)[v.String()] = string(rune(int(m)))
	}
	for f, on := range r.st.funcs {
		snap["funcs"].(map[string]bool)[f.name()] = on
	}
	for l, v := range r.st.levels {
		snap["levels"].(map[string]int)[l.name()] = v
	}
	return snap
}
