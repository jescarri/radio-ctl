package civ

// Command bytes (C_*) from Hamlib icom_defs.h — the subset the IC-910 uses.
const (
	C_SND_FREQ     = 0x00 // Send frequency data (transceive; radio-pushed).
	C_SND_MODE     = 0x01 // Send mode data (transceive; radio-pushed).
	C_SET_FREQ     = 0x05 // Set frequency.
	C_RD_FREQ      = 0x03 // Read frequency.
	C_SET_MODE     = 0x06 // Set mode.
	C_RD_MODE      = 0x04 // Read mode.
	C_SET_VFO      = 0x07 // Select VFO / MAIN-SUB / memory mode.
	C_SET_MEM      = 0x08 // Select memory channel.
	C_WR_MEM       = 0x09 // Write current settings to memory.
	C_MEM2VFO      = 0x0A // Transfer memory contents to VFO.
	C_CLR_MEM      = 0x0B // Clear memory channel (D10).
	C_R_O_DUP_OFFS = 0x0C // Read duplex offset.
	C_CTL_DUP_OFFS = 0x0D // Set duplex offset.
	C_CTL_SCAN     = 0x0E // Control scan.
	C_CTL_SPL      = 0x0F // Control split/duplex.
	C_SET_TS       = 0x10 // Set tuning step.
	C_CTL_ATT      = 0x11 // Control attenuator.
	C_CTL_ANT      = 0x12 // Select antenna.
	C_CTL_LVL      = 0x14 // Control level.
	C_RD_SQSM      = 0x15 // Read squelch/meters (D9).
	C_CTL_FUNC     = 0x16 // Control function.
	C_SEND_CW      = 0x17 // Send CW (Morse).
	C_SET_PWR      = 0x18 // Set power state.
	C_RD_TRXID     = 0x19 // Read transceiver ID.
	C_CTL_MEM      = 0x1A // Control memory parameters (IC-910H only).
	C_SET_TONE     = 0x1B // Set CTCSS/DCS tone.
	C_CTL_PTT      = 0x1C // Control PTT.
	C_CTL_RIT      = 0x21 // Control RIT/XIT (D1).
)

// Sub-command bytes for C_SET_MODE: the mode byte itself (see Mode constants).
// Passband sub for C_SET_MODE on a 2-width rig: PD_NARROW_2 (0x02), else omit.

// Sub-commands for C_SET_VFO (S_VFO_*).
const (
	S_VFO_A    = 0x00 // VFO A.
	S_VFO_B    = 0x01 // VFO B.
	S_VFO_MAIN = 0xD0 // MAIN VFO.
	S_VFO_SUB  = 0xD1 // SUB VFO.
	S_VFO_XCHG = 0xB0 // Exchange MAIN/SUB.
	S_VFO_BTOA = 0xA0 // B to A.
)

// Sub-commands for C_CTL_SCAN (S_SCAN_*).
const (
	S_SCAN_STOP       = 0x00
	S_SCAN_START_MEM  = 0x01
	S_SCAN_PROG       = 0x02
	S_SCAN_RESUME_OFF = 0xD0
	S_SCAN_RESUME_ON  = 0xD3
)

// Sub-commands for C_CTL_SPL (S_SPL_*).
const (
	S_SPL_OFF     = 0x00 // Split off.
	S_SPL_ON      = 0x01 // Split on.
	S_SPL_SIMPLEX = 0x10 // Simplex.
	S_SPL_DUP_NEG = 0x11 // Duplex minus.
	S_SPL_DUP_POS = 0x12 // Duplex plus.
)

// Sub-commands for C_CTL_ATT (S_ATT_*). IC-910 preamp/attenuator = 20 dB.
const (
	S_ATT_OFF  = 0x00
	S_ATT_6DB  = 0x06
	S_ATT_10DB = 0x10
	S_ATT_20DB = 0x20
)

// Sub-commands for C_CTL_ANT (S_ANT_*).
const (
	S_ANT_1 = 0x00
	S_ANT_2 = 0x01
)

// Sub-commands for C_CTL_LVL (S_LV_*).
const (
	S_LV_AF       = 0x01
	S_LV_RF       = 0x02
	S_LV_SQL      = 0x03
	S_LV_IF       = 0x04
	S_LV_APF      = 0x05
	S_LV_NR       = 0x06
	S_LV_CWPITCH  = 0x09
	S_LV_RFPWR    = 0x0A
	S_LV_MICGAIN  = 0x0B
	S_LV_KEYSPD   = 0x0C
	S_LV_NOTCHF   = 0x0D
	S_LV_COMP     = 0x0E
	S_LV_VOXGAIN  = 0x16
	S_LV_ANTIVOX  = 0x17
	S_LV_CONTRAST = 0x18
	S_LV_BRIGHT   = 0x19
)

// Sub-commands for C_RD_SQSM (S_METER_*).
const (
	S_METER_SQL  = 0x01
	S_METER_SML  = 0x02
	S_METER_RFML = 0x11
	S_METER_SWR  = 0x12
	S_METER_ALC  = 0x13
	S_METER_COMP = 0x14
)

// Sub-commands for C_CTL_FUNC (S_FUNC_*).
const (
	S_FUNC_PAMP    = 0x02
	S_FUNC_AGC     = 0x12
	S_FUNC_NB      = 0x22
	S_FUNC_APF     = 0x32
	S_FUNC_NR      = 0x40
	S_FUNC_ANF     = 0x41
	S_FUNC_TONE    = 0x42
	S_FUNC_TSQL    = 0x43
	S_FUNC_COMP    = 0x44
	S_FUNC_VOX     = 0x46
	S_FUNC_BKIN    = 0x47
	S_FUNC_AFC     = 0x4A
	S_FUNC_DIAL_LK = 0x50
	S_FUNC_SATM    = 0x5A
)

// Sub-commands for C_SET_PWR (S_PWR_*).
const (
	S_PWR_OFF     = 0x00
	S_PWR_ON      = 0x01
	S_PWR_STANDBY = 0x02
)

// Sub-commands for C_CTL_PTT (S_PTT_*); data byte 0=off, 1=on.
const (
	S_PTT = 0x00
)

// Sub-commands for C_CTL_RIT (S_RIT_*).
const (
	S_RIT_FREQ = 0x00
	S_RIT_RIT  = 0x01
	S_RIT_XIT  = 0x02
)

// Sub-commands for C_SET_TONE (S_TONE_*).
const (
	S_TONE_RPTR = 0x00 // Repeater CTCSS.
	S_TONE_SQL  = 0x01 // SQL CTCSS.
	S_TONE_DTCS = 0x02 // DCS code (D6).
)

// Sub-commands for C_CTL_MEM — IC-910H only (S_MEM_*).
const (
	S_MEM_RDWR_MEM   = 0x00 // Read/write memory channel.
	S_MEM_SATMEM     = 0x01 // Satellite memory (D2).
	S_MEM_VOXGAIN    = 0x02
	S_MEM_VOXDELAY   = 0x03
	S_MEM_ANTIVOX    = 0x04
	S_MEM_RIT        = 0x06 // RIT select: 0=OFF, 1=ON, 2=sub-dial (D1).
	S_MEM_SATMODE910 = 0x07 // Satellite mode on/off (D2).
	S_MEM_BANDSCOPE  = 0x08 // Simple bandscope on/off (D3).
)

// IsReadCommand reports whether cmd is a read/readback command (as opposed to a
// state-changing control/set). Reads and background polling are low priority on
// the writer queue so that active VFO control writes (Gpredict-style continuous
// set_freq) are never starved by them.
func IsReadCommand(cmd byte) bool {
	switch cmd {
	case C_RD_FREQ, C_RD_MODE, C_R_O_DUP_OFFS, C_RD_SQSM, C_RD_TRXID:
		return true
	default:
		return false
	}
}

// TuningStep maps a tuning step in Hz to its C_SET_TS sub-command code
// (Hamlib ic910_ts_sc_list, rigs/icom/icom.c).
var TuningStepsIC910 = []struct {
	Hz   int
	Code byte
}{
	{1, 0x00}, {10, 0x01}, {50, 0x02}, {100, 0x03}, {1000, 0x04},
	{5000, 0x05}, {6250, 0x06}, {10000, 0x07}, {12500, 0x08},
	{20000, 0x09}, {25000, 0x10}, {100000, 0x11},
}

// AGC data values for C_CTL_FUNC S_FUNC_AGC (Hamlib D_AGC_*).
const (
	D_AGC_OFF       = 0x00
	D_AGC_SUPERFAST = 0x01
	D_AGC_FAST      = 0x02
	D_AGC_SLOW      = 0x03
	D_AGC_USER      = 0x04
	D_AGC_MID       = 0x05
	D_AGC_AUTO      = 0x06
)

// Memory-mode selection: C_SET_MEM with no data selects memory mode (Hamlib
// icom_set_vfo(RIG_VFO_MEM)); with a 1- or 2-byte BCD channel it selects the
// channel (icom_set_mem).

// EncodeMemChannel encodes a memory channel number the way icom_set_mem does:
// 1 BCD byte below 100, 2 big-endian BCD bytes from 100 up (edges/call).
func EncodeMemChannel(ch int) ([]byte, error) {
	if ch < 0 || ch > 9999 {
		return nil, ErrBCDRange
	}
	if ch < 100 {
		return ToBCDBE(uint64(ch), 2)
	}
	return ToBCDBE(uint64(ch), 4)
}

// OffsetBytesIC910 is the repeater-offset field length (Hamlib OFFS_LEN): 3
// little-endian BCD bytes counting 100 Hz units (600 kHz -> 00 60 00).
const OffsetBytesIC910 = 3
