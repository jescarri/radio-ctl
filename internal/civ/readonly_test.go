package civ

import "testing"

func TestIsReadOnlyFrame(t *testing.T) {
	f := func(cmd byte, sub int, data ...byte) []byte {
		return BuildFrame(0x60, CTRLID, cmd, sub, data)
	}
	cases := []struct {
		name  string
		frame []byte
		want  bool
	}{
		// Queries the guard must let through.
		{"read freq", f(C_RD_FREQ, SNone), true},
		{"read mode", f(C_RD_MODE, SNone), true},
		{"read offset", f(C_R_O_DUP_OFFS, SNone), true},
		{"read split", f(C_CTL_SPL, SNone), true},
		{"read ts", f(C_SET_TS, SNone), true},
		{"read att", f(C_CTL_ATT, SNone), true},
		{"read ant", f(C_CTL_ANT, SNone), true},
		{"read AF", f(C_CTL_LVL, S_LV_AF), true},
		{"read S-meter", f(C_RD_SQSM, S_METER_SML), true},
		{"read NB", f(C_CTL_FUNC, S_FUNC_NB), true},
		{"read rptr tone", f(C_SET_TONE, S_TONE_RPTR), true},
		{"read RIT", f(C_CTL_RIT, S_RIT_FREQ), true},
		{"read trx id", f(C_RD_TRXID, 0x00), true},
		{"read satmode", f(C_CTL_MEM, S_MEM_SATMODE910), true},
		{"read ptt", f(C_CTL_PTT, S_PTT), true},

		// Writes the guard must block.
		{"PTT on", f(C_CTL_PTT, S_PTT, 0x01), false},
		{"PTT off", f(C_CTL_PTT, S_PTT, 0x00), false},
		{"set freq", f(C_SET_FREQ, SNone, 0, 0, 0, 0x45, 0x01), false},
		{"set mode", f(C_SET_MODE, int(ModeUSB)), false},
		{"select VFO", f(C_SET_VFO, S_VFO_MAIN), false},
		{"select memory mode", f(C_SET_MEM, SNone), false},
		{"select memory ch", f(C_SET_MEM, SNone, 0x00, 0x12), false},
		{"write mem", f(C_WR_MEM, SNone), false},
		{"mem to vfo", f(C_MEM2VFO, SNone), false},
		{"clear mem", f(C_CLR_MEM, SNone), false},
		{"scan start", f(C_CTL_SCAN, S_SCAN_START_MEM), false},
		{"split on", f(C_CTL_SPL, S_SPL_ON), false},
		{"set ts", f(C_SET_TS, 0x01), false},
		{"att on", f(C_CTL_ATT, S_ATT_20DB), false},
		{"ant 2", f(C_CTL_ANT, S_ANT_2), false},
		{"set AF", f(C_CTL_LVL, S_LV_AF, 0x01, 0x28), false},
		{"set NB", f(C_CTL_FUNC, S_FUNC_NB, 0x01), false},
		{"send CW", f(C_SEND_CW, SNone, 'C', 'Q'), false},
		{"power off", f(C_SET_PWR, S_PWR_OFF), false},
		{"set tone", f(C_SET_TONE, S_TONE_RPTR, 0x00, 0x08, 0x85), false},
		{"set satmode", f(C_CTL_MEM, S_MEM_SATMODE910, 0x01), false},
		{"mem rdwr", f(C_CTL_MEM, S_MEM_RDWR_MEM), false},
		{"set offset", f(C_CTL_DUP_OFFS, SNone, 0x00, 0x60, 0x00), false},
		{"trx id odd sub", f(C_RD_TRXID, 0x01), false},

		// Malformed.
		{"short", []byte{PR, PR, 0x60}, false},
		{"no FI", []byte{PR, PR, 0x60, 0xE0, C_RD_FREQ, 0x00}, false},
		{"no preamble", []byte{0x00, PR, 0x60, 0xE0, C_RD_FREQ, FI}, false},
	}
	for _, c := range cases {
		if got := IsReadOnlyFrame(c.frame); got != c.want {
			t.Errorf("%s: IsReadOnlyFrame(% x) = %v, want %v", c.name, c.frame, got, c.want)
		}
	}
}

func TestIsPTTWriteAndTransmit(t *testing.T) {
	on := BuildFrame(0x60, CTRLID, C_CTL_PTT, S_PTT, []byte{1})
	off := BuildFrame(0x60, CTRLID, C_CTL_PTT, S_PTT, []byte{0})
	read := BuildFrame(0x60, CTRLID, C_CTL_PTT, S_PTT, nil)
	cw := BuildFrame(0x60, CTRLID, C_SEND_CW, SNone, []byte("CQ"))
	freq := BuildFrame(0x60, CTRLID, C_SET_FREQ, SNone, []byte{0, 0, 0, 0x45, 1})

	if !IsPTTWrite(on) || !IsPTTWrite(off) {
		t.Fatal("PTT on/off frames must be classified as PTT writes")
	}
	if IsPTTWrite(read) {
		t.Fatal("PTT read query must not be a PTT write")
	}
	if !IsTransmitFrame(on) || !IsTransmitFrame(cw) {
		t.Fatal("PTT write and CW send must be transmit frames")
	}
	if IsTransmitFrame(freq) || IsTransmitFrame(read) {
		t.Fatal("set freq / PTT read must not be transmit frames")
	}
}
