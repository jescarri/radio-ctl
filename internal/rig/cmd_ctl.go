package rig

import (
	"math"
	"sort"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/civ"
)

// Value is a Hamlib value_t for levels: float levels use F (0.0..1.0), integer
// levels use I.
type Value struct {
	I int
	F float32
}

// levelSpec describes one IC-910 level (IC910_LEVEL_ALL + RAWSTR/STRENGTH).
type levelSpec struct {
	name  string
	idx   int  // Hamlib setting bit index
	float bool // RIG_LEVEL_IS_FLOAT
	get   bool
	set   bool
	cmd   byte
	sub   byte
	width int // data bytes (BCD big-endian)
}

// Hamlib setting indices and CI-V locations (icom_get_level/icom_set_level,
// ic910_get_level for VOXDELAY, IC-910 special cases for VOXGAIN/ANTIVOX).
var levelSpecs = []levelSpec{
	{"PREAMP", 0, false, true, true, civ.C_CTL_FUNC, civ.S_FUNC_PAMP, 1},
	{"ATT", 1, false, true, true, civ.C_CTL_ATT, 0, 0},
	{"VOXDELAY", 2, false, true, true, civ.C_CTL_MEM, civ.S_MEM_VOXDELAY, 1},
	{"AF", 3, true, true, true, civ.C_CTL_LVL, civ.S_LV_AF, 2},
	{"RF", 4, true, true, true, civ.C_CTL_LVL, civ.S_LV_RF, 2},
	{"SQL", 5, true, true, true, civ.C_CTL_LVL, civ.S_LV_SQL, 2},
	{"IF", 6, false, true, true, civ.C_CTL_LVL, civ.S_LV_IF, 2},
	{"NR", 8, true, true, true, civ.C_CTL_LVL, civ.S_LV_NR, 2},
	{"CWPITCH", 11, false, true, true, civ.C_CTL_LVL, civ.S_LV_CWPITCH, 2},
	{"RFPOWER", 12, true, true, true, civ.C_CTL_LVL, civ.S_LV_RFPWR, 2},
	{"MICGAIN", 13, true, true, true, civ.C_CTL_LVL, civ.S_LV_MICGAIN, 2},
	{"KEYSPD", 14, false, true, true, civ.C_CTL_LVL, civ.S_LV_KEYSPD, 2},
	{"COMP", 16, true, true, true, civ.C_CTL_LVL, civ.S_LV_COMP, 2},
	{"VOXGAIN", 21, true, true, true, civ.C_CTL_MEM, civ.S_MEM_VOXGAIN, 2},
	{"ANTIVOX", 22, true, true, true, civ.C_CTL_MEM, civ.S_MEM_ANTIVOX, 2},
	{"RAWSTR", 26, false, true, false, civ.C_RD_SQSM, civ.S_METER_SML, 2},
	{"STRENGTH", 30, false, true, false, civ.C_RD_SQSM, civ.S_METER_SML, 2},
}

func findLevel(name string) (levelSpec, bool) {
	for _, l := range levelSpecs {
		if l.name == name {
			return l, true
		}
	}
	return levelSpec{}, false
}

func levelIsFloat(name string) bool {
	l, _ := findLevel(name)
	return l.float
}

// LevelInfo describes a level for listings.
type LevelInfo struct {
	Name  string
	Index int
	Float bool
	Get   bool
	Set   bool
}

// Levels lists the IC-910 levels in Hamlib bit order.
func Levels() []LevelInfo {
	out := make([]LevelInfo, 0, len(levelSpecs))
	for _, l := range levelSpecs {
		out = append(out, LevelInfo{l.name, l.idx, l.float, l.get, l.set})
	}
	return out
}

// HasGetLevel / HasSetLevel report rig_has_get_level / rig_has_set_level.
func HasGetLevel(name string) bool { l, ok := findLevel(name); return ok && l.get }
func HasSetLevel(name string) bool { l, ok := findLevel(name); return ok && l.set }

// cw_lookup (rigs/icom/icom.c): raw knob value -> WPM.
var cwLookup = [43][2]int{
	{0, 6}, {7, 7}, {12, 8}, {19, 9}, {25, 10}, {31, 11}, {37, 12}, {43, 13},
	{49, 14}, {55, 15}, {61, 16}, {67, 17}, {73, 18}, {79, 19}, {84, 20},
	{91, 21}, {97, 22}, {103, 23}, {108, 24}, {114, 25}, {121, 26}, {128, 27},
	{134, 28}, {140, 29}, {144, 30}, {151, 31}, {156, 32}, {164, 33}, {169, 34},
	{175, 35}, {182, 36}, {188, 37}, {192, 38}, {199, 39}, {203, 40}, {211, 41},
	{215, 42}, {224, 43}, {229, 44}, {234, 45}, {239, 46}, {244, 47}, {250, 48},
}

// GetLevel reads a level (rig_get_level). Unknown names are EINVAL, like
// rigctld's get_level.
func (s *Session) GetLevel(v VFO, name string) (Value, error) {
	l, ok := findLevel(name)
	if !ok || !l.get {
		return Value{}, errf(EINVAL, "get_level", "level %q not available", name)
	}
	var out Value
	err := s.onVFO(v, func(VFO) error {
		sub := int(l.sub)
		if l.cmd == civ.C_CTL_ATT {
			sub = civ.SNone
		}
		p, err := s.query("get_level", l.cmd, sub, 1)
		if err != nil {
			return err
		}
		raw := civ.DecodeLevel(p)
		switch l.name {
		case "STRENGTH":
			out.I = rawToStrength(raw)
			s.r.st.update(func(st *state) { st.smeter = raw })
		case "RAWSTR":
			out.I = raw
			s.r.st.update(func(st *state) { st.smeter = raw })
		case "PREAMP":
			if raw == 0 {
				out.I = 0
			} else if raw <= len(PreampList) {
				out.I = PreampList[raw-1]
			} else {
				return errf(EPROTO, "get_level", "unexpected preamp value %d", raw)
			}
		case "CWPITCH":
			out.I = int(math.Round(float64(float32(300.0) + float32(raw)*600.0/255.0)))
		case "KEYSPD":
			out.I = raw
			for _, e := range cwLookup {
				if e[0] >= raw {
					out.I = e[1]
					break
				}
			}
		default:
			if l.float {
				out.F = float32(raw) / 255
			} else {
				out.I = raw
			}
		}
		s.r.st.update(func(st *state) { st.levels[l.name] = out })
		return nil
	})
	return out, err
}

// SetLevel writes a level (rig_set_level → icom_set_level). Read-only levels
// are ENAVAIL, like rigctld's set_level for a level the rig cannot set.
func (s *Session) SetLevel(v VFO, name string, val Value) error {
	l, ok := findLevel(name)
	if !ok || !l.set {
		return errf(ENAVAIL, "set_level", "level %q cannot be set", name)
	}
	icomVal := val.I
	if l.float {
		icomVal = int(val.F * 255) // C float->int truncation
	}
	var data []byte
	sub := int(l.sub)
	switch l.name {
	case "PREAMP":
		switch {
		case val.I == 0:
			data = []byte{0}
		case val.I == PreampList[0]:
			data = []byte{1}
		default:
			return errf(EINVAL, "set_level", "preamp %d dB not available", val.I)
		}
	case "ATT":
		sub = (val.I/10)<<4 | (val.I % 10) // dB in BCD as the sub-command
	case "KEYSPD":
		w := val.I
		if w < 6 {
			w = 6
		} else if w > 48 {
			w = 48
		}
		icomVal = w
		for _, e := range cwLookup {
			if e[1] == w {
				icomVal = e[0]
				break
			}
		}
	case "CWPITCH":
		hz := val.I
		if hz < 300 {
			hz = 300
		} else if hz >= 900 {
			hz = 900
		}
		icomVal = int(math.Round(float64((float32(hz) - 300) * (255.0 / 600.0))))
	}
	if data == nil && l.width > 0 {
		b, err := civ.ToBCDBE(uint64(max(icomVal, 0)), l.width*2)
		if err != nil {
			return errf(EINVAL, "set_level", "value out of range")
		}
		data = b
	}
	return s.onVFO(v, func(VFO) error {
		if err := s.set("set_level", l.cmd, sub, data); err != nil {
			return err
		}
		s.r.st.update(func(st *state) { st.levels[l.name] = val })
		f := float64(val.I)
		if l.float {
			f = float64(val.F)
		}
		s.r.bus.Publish(Event{Kind: EventLevel, Name: l.name, Value: ptrF(f), Source: "cat"})
		return nil
	})
}

// funcSpec describes one IC-910 function (IC910_FUNC_ALL + RESUME).
type funcSpec struct {
	name string
	idx  int
	get  bool
	cmd  byte
	sub  byte
}

var funcSpecs = []funcSpec{
	{"NB", 1, true, civ.C_CTL_FUNC, civ.S_FUNC_NB},
	{"COMP", 2, true, civ.C_CTL_FUNC, civ.S_FUNC_COMP},
	{"VOX", 3, true, civ.C_CTL_FUNC, civ.S_FUNC_VOX},
	{"TONE", 4, true, civ.C_CTL_FUNC, civ.S_FUNC_TONE},
	{"TSQL", 5, true, civ.C_CTL_FUNC, civ.S_FUNC_TSQL},
	{"FBKIN", 7, true, civ.C_CTL_FUNC, civ.S_FUNC_BKIN},
	{"ANF", 8, true, civ.C_CTL_FUNC, civ.S_FUNC_ANF},
	{"NR", 9, true, civ.C_CTL_FUNC, civ.S_FUNC_NR},
	{"AFC", 25, true, civ.C_CTL_FUNC, civ.S_FUNC_AFC},
	{"SATMODE", 26, true, civ.C_CTL_MEM, civ.S_MEM_SATMODE910},
	{"SCOPE", 27, true, civ.C_CTL_MEM, civ.S_MEM_BANDSCOPE},
	{"RESUME", 28, false, civ.C_CTL_SCAN, 0},
}

func findFunc(name string) (funcSpec, bool) {
	for _, f := range funcSpecs {
		if f.name == name {
			return f, true
		}
	}
	return funcSpec{}, false
}

// FuncInfo describes a function for listings.
type FuncInfo struct {
	Name  string
	Index int
	Get   bool
}

// Funcs lists the IC-910 functions in Hamlib bit order.
func Funcs() []FuncInfo {
	out := make([]FuncInfo, 0, len(funcSpecs))
	for _, f := range funcSpecs {
		out = append(out, FuncInfo{f.name, f.idx, f.get})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// HasGetFunc / HasSetFunc report rig_has_get_func / rig_has_set_func.
func HasGetFunc(name string) bool { f, ok := findFunc(name); return ok && f.get }
func HasSetFunc(name string) bool { _, ok := findFunc(name); return ok }

// GetFunc reads a function state (icom_get_func / ic910_get_func).
func (s *Session) GetFunc(v VFO, name string) (bool, error) {
	f, ok := findFunc(name)
	if !ok || !f.get {
		return false, errf(EINVAL, "get_func", "function %q not available", name)
	}
	var on bool
	err := s.onVFO(v, func(eff VFO) error {
		p, err := s.query("get_func", f.cmd, int(f.sub), 1)
		if err != nil {
			return err
		}
		if f.name == "FBKIN" {
			on = p[0] == 2 // full break-in; 1 is semi break-in
		} else {
			on = civ.FromBCDBE(p[:1]) != 0
		}
		s.r.st.update(func(st *state) {
			st.funcs[f.name] = on
			switch f.name {
			case "SATMODE":
				st.satmode = on
			case "SCOPE":
				st.scope = on
			}
		})
		toneFlag(s, eff, f.name, on)
		return nil
	})
	return on, err
}

// toneFlag records per-receiver tone encoder / tone squelch state.
func toneFlag(s *Session, eff VFO, name string, on bool) string {
	switch name {
	case "TONE":
		return s.r.st.displayUpdate(eff, func(d *Display) { d.ToneOn = on })
	case "TSQL":
		return s.r.st.displayUpdate(eff, func(d *Display) { d.TSQLOn = on })
	}
	return s.r.st.key(eff)
}

// SetFunc switches a function (icom_set_func / ic910_set_func). With transmit
// disabled, VOX cannot be switched on over CAT (VOX keys the transmitter from
// microphone audio).
func (s *Session) SetFunc(v VFO, name string, on bool) error {
	f, ok := findFunc(name)
	if !ok {
		return errf(ENAVAIL, "set_func", "function %q not available", name)
	}
	if f.name == "VOX" && on && !s.r.allowTX {
		return errf(ERJCTED, "set_func", "VOX would key the transmitter; transmit is disabled on this daemon")
	}
	sub := int(f.sub)
	var data []byte
	switch f.name {
	case "RESUME":
		sub = civ.S_SCAN_RESUME_OFF
		if on {
			sub = civ.S_SCAN_RESUME_ON
		}
	case "FBKIN":
		data = []byte{0}
		if on {
			data = []byte{2}
		}
	default:
		data = []byte{boolByte(on)}
	}
	return s.onVFO(v, func(eff VFO) error {
		if err := s.set("set_func", f.cmd, sub, data); err != nil {
			return err
		}
		band := toneFlag(s, eff, f.name, on)
		s.r.st.update(func(st *state) {
			st.funcs[f.name] = on
			switch f.name {
			case "SATMODE":
				st.satmode = on
				if !on {
					st.split = SplitOff
				}
			case "SCOPE":
				st.scope = on
			}
		})
		kind := EventFunc
		if f.name == "SATMODE" {
			kind = EventSat
		}
		s.r.bus.Publish(Event{Kind: kind, VFO: band, Name: f.name, On: ptrB(on), Source: "cat"})
		return nil
	})
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// --- IC-910 extras exposed through the HTTP API ------------------------------

// AGC values reported by C_CTL_FUNC S_FUNC_AGC.
var AGCNames = map[int]string{
	civ.D_AGC_OFF: "OFF", civ.D_AGC_SUPERFAST: "SUPERFAST", civ.D_AGC_FAST: "FAST",
	civ.D_AGC_SLOW: "SLOW", civ.D_AGC_USER: "USER", civ.D_AGC_MID: "MEDIUM", civ.D_AGC_AUTO: "AUTO",
}

// GetAGC reads the AGC setting (16 12). The IC-910 is not declared with an AGC
// level in Hamlib, but the radio answers the query.
func (s *Session) GetAGC() (int, error) {
	p, err := s.query("get_agc", civ.C_CTL_FUNC, civ.S_FUNC_AGC, 1)
	if err != nil {
		return 0, err
	}
	v := int(p[0])
	s.r.st.update(func(st *state) { st.misc["agc"] = v })
	return v, nil
}

// SetAGC writes the AGC setting.
func (s *Session) SetAGC(v int) error {
	if _, ok := AGCNames[v]; !ok {
		return errf(EINVAL, "set_agc", "unknown AGC value %d", v)
	}
	if err := s.set("set_agc", civ.C_CTL_FUNC, civ.S_FUNC_AGC, []byte{byte(v)}); err != nil {
		return err
	}
	s.r.st.update(func(st *state) { st.misc["agc"] = v })
	return nil
}

// GetRITSelect reads the IC-910H RIT switch (1A 06: 0 off, 1 on, 2 sub dial).
// The IC-910 has no CAT command for the RIT offset itself.
func (s *Session) GetRITSelect() (int, error) {
	p, err := s.query("get_rit_select", civ.C_CTL_MEM, civ.S_MEM_RIT, 1)
	if err != nil {
		return 0, err
	}
	v := int(p[0])
	s.r.st.update(func(st *state) { st.misc["rit_select"] = v })
	return v, nil
}

// SetRITSelect writes the RIT switch.
func (s *Session) SetRITSelect(v int) error {
	if v < 0 || v > 2 {
		return errf(EINVAL, "set_rit_select", "RIT select must be 0 (off), 1 (on) or 2 (sub dial)")
	}
	if err := s.set("set_rit_select", civ.C_CTL_MEM, civ.S_MEM_RIT, []byte{byte(v)}); err != nil {
		return err
	}
	s.r.st.update(func(st *state) { st.misc["rit_select"] = v })
	return nil
}
