package rigctld

// Argument flags (rigctl_parse.c ARG_*).
const (
	argIn1    = 0x01
	argOut1   = 0x02
	argIn2    = 0x04
	argOut2   = 0x08
	argIn3    = 0x10
	argOut3   = 0x20
	argIn4    = 0x40
	argOut4   = 0x80
	argOut5   = 0x100
	argInLine = 0x4000
	argNoVFO  = 0x8000

	argIn  = argIn1 | argIn2 | argIn3 | argIn4
	argOut = argOut1 | argOut2 | argOut3 | argOut4 | argOut5
)

type handler func(c *call) int

// cmdEntry is one row of upstream's test_list.
type cmdEntry struct {
	cmd   byte
	name  string
	fn    handler
	flags int
	arg   [6]string // arg1..arg6 names ("" = NULL)
}

func (e *cmdEntry) argName(i int) string { return e.arg[i-1] }

func a(names ...string) [6]string {
	var out [6]string
	copy(out[:], names)
	return out
}

// table mirrors test_list[] in tests/rigctl_parse.c (Hamlib master), in the
// same order. Streaming (0xb0-0xba) entries are included because clients may
// probe them.
var table []*cmdEntry

func init() {
	table = []*cmdEntry{
		{'F', "set_freq", hSetFreq, argIn1, a("Frequency")},
		{'f', "get_freq", hGetFreq, argOut, a("Frequency")},
		{'M', "set_mode", hSetMode, argIn, a("Mode", "Passband")},
		{'m', "get_mode", hGetMode, argOut, a("Mode", "Passband")},
		{'I', "set_split_freq", hSetSplitFreq, argIn, a("TX Frequency")},
		{'i', "get_split_freq", hGetSplitFreq, argOut, a("TX Frequency")},
		{'X', "set_split_mode", hSetSplitMode, argIn, a("TX Mode", "TX Passband")},
		{'x', "get_split_mode", hGetSplitMode, argOut, a("TX Mode", "TX Passband")},
		{'K', "set_split_freq_mode", hSetSplitFreqMode, argIn, a("TX Frequency", "TX Mode", "TX Passband")},
		{'k', "get_split_freq_mode", hGetSplitFreqMode, argOut, a("TX Frequency", "TX Mode", "TX Passband")},
		{'S', "set_split_vfo", hSetSplitVFO, argIn, a("Split", "TX VFO")},
		{'s', "get_split_vfo", hGetSplitVFO, argOut, a("Split", "TX VFO")},
		{'N', "set_ts", hSetTS, argIn, a("Tuning Step")},
		{'n', "get_ts", hGetTS, argOut, a("Tuning Step")},
		{'L', "set_level", hSetLevel, argIn, a("Level", "Level Value")},
		{'l', "get_level", hGetLevel, argIn1 | argOut2, a("Level", "Level Value")},
		{'U', "set_func", hSetFunc, argIn, a("Func", "Func Status")},
		{'u', "get_func", hGetFunc, argIn1 | argOut2, a("Func", "Func Status")},
		{'P', "set_parm", hSetParm, argIn | argNoVFO, a("Parm", "Parm Value")},
		{'p', "get_parm", hGetParm, argIn1 | argOut2 | argNoVFO, a("Parm", "Parm Value")},
		{'G', "vfo_op", hVFOOp, argIn, a("Mem/VFO Op")},
		{'g', "scan", hScan, argIn, a("Scan Fct", "Scan Channel")},
		{'A', "set_trn", hDeprecated, argIn | argNoVFO, a("Transceive")},
		{'a', "get_trn", hDeprecated, argOut | argNoVFO, a("Transceive")},
		{'R', "set_rptr_shift", hSetRptrShift, argIn, a("Repeater Shift")},
		{'r', "get_rptr_shift", hNotAvail, argOut, a("Repeater Shift")},
		{'O', "set_rptr_offs", hSetRptrOffs, argIn, a("Repeater Offset")},
		{'o', "get_rptr_offs", hGetRptrOffs, argOut, a("Repeater Offset")},
		{'C', "set_ctcss_tone", hSetCTCSSTone, argIn, a("CTCSS Tone")},
		{'c', "get_ctcss_tone", hGetCTCSSTone, argOut, a("CTCSS Tone")},
		{'D', "set_dcs_code", hSetUnsignedNotAvail, argIn, a("DCS Code")},
		{'d', "get_dcs_code", hNotAvail, argOut, a("DCS Code")},
		{0x90, "set_ctcss_sql", hSetCTCSSSql, argIn, a("CTCSS Squelch")},
		{0x91, "get_ctcss_sql", hGetCTCSSSql, argOut, a("CTCSS Squelch")},
		{0x92, "set_dcs_sql", hSetUnsignedNotAvail, argIn, a("DCS Squelch")},
		{0x93, "get_dcs_sql", hNotAvail, argOut, a("DCS Squelch")},
		{'V', "set_vfo", hSetVFO, argIn | argNoVFO, a("VFO")},
		{'v', "get_vfo", hNotAvail, argNoVFO | argOut, a("VFO")},
		{'T', "set_ptt", hSetPTT, argIn, a("PTT")},
		{'t', "get_ptt", hGetPTT, argOut, a("PTT")},
		{'E', "set_mem", hSetMem, argIn, a("Memory#")},
		{'e', "get_mem", hNotAvail, argOut, a("Memory#")},
		{'H', "set_channel", hSetChannel, argIn | argNoVFO, a("Channel")},
		{'h', "get_channel", hGetChannel, argIn | argNoVFO, a("Channel", "Read Only")},
		{'B', "set_bank", hSetIntNotAvail, argIn, a("Bank")},
		{'_', "get_info", hGetInfo, argOut | argNoVFO, a("Info")},
		{'J', "set_rit", hSetIntNotAvail, argIn, a("RIT")},
		{'j', "get_rit", hNotAvail, argOut, a("RIT")},
		{'Z', "set_xit", hSetIntNotAvail, argIn, a("XIT")},
		{'z', "get_xit", hNotAvail, argOut, a("XIT")},
		{'Y', "set_ant", hSetAnt, argIn, a("Antenna", "Option")},
		{'y', "get_ant", hGetAnt, argIn1 | argOut2, a("AntCurr", "Option", "AntTx", "AntRx")},
		{0x87, "set_powerstat", hSetIntNotAvail, argIn | argNoVFO, a("Power Status")},
		{0x88, "get_powerstat", hGetPowerstat, argOut | argNoVFO, a("Power Status")},
		{0x89, "send_dtmf", hNotAvail, argIn | argNoVFO, a("Digits")},
		{0x8a, "recv_dtmf", hNotAvail, argOut | argNoVFO, a("Digits")},
		{'w', "send_cmd", hSendCmd, argIn1 | argInLine | argOut2 | argNoVFO, a("Command", "Reply")},
		{'W', "send_cmd_rx", hSendCmd, argIn | argOut2 | argNoVFO, a("Command", "Reply")},
		{'*', "reset", hSetIntNotAvail, argIn | argNoVFO, a("Reset")},
		{'b', "send_morse", hNotAvail, argIn | argNoVFO | argInLine, a("Morse")},
		{0xbb, "stop_morse", hNotAvail, argNoVFO, a()},
		{0xbc, "wait_morse", hWaitMorse, argNoVFO, a()},
		{0x94, "send_voice_mem", hSetIntNotAvail, argNoVFO | argIn, a("Voice Mem#")},
		{0xab, "stop_voice_mem", hNotAvail, argNoVFO, a()},
		{0x8b, "get_dcd", hGetDCD, argOut | argNoVFO, a("DCD")},
		{0x97, "uplink", hUplink, argIn | argNoVFO, a("1=Sub,2=Main")},
		{0x8d, "set_twiddle", hSetTwiddle, argIn | argNoVFO, a("Timeout (secs)")},
		{0x8e, "get_twiddle", hGetTwiddle, argOut | argNoVFO, a("Timeout (secs)")},
		{0x95, "set_cache", hSetCache, argIn | argNoVFO, a("Timeout (msecs)")},
		{0x96, "get_cache", hGetCache, argOut | argNoVFO, a("Timeout (msecs)")},
		{'2', "power2mW", hPower2mW, argIn1 | argIn2 | argIn3 | argOut1 | argNoVFO, a("Power [0.0..1.0]", "Frequency", "Mode", "Power mW")},
		{'4', "mW2power", hMW2power, argIn1 | argIn2 | argIn3 | argOut1 | argNoVFO, a("Power mW", "Freq", "Mode", "Power [0.0..1.0]")},
		{'1', "dump_caps", hDumpCaps, argNoVFO, a()},
		{'3', "dump_conf", hDumpConf, argNoVFO, a()},
		{0x8f, "dump_state", hDumpState, argOut | argNoVFO, a()},
		{0xf0, "chk_vfo", hChkVFO, argNoVFO, a("ChkVFO")},
		{0xf2, "set_vfo_opt", hSetVFOOpt, argNoVFO | argIn, a("Status")},
		{0xf3, "get_vfo_info", hGetVFOInfo, argIn1 | argNoVFO | argOut5, a("VFO", "Freq", "Mode", "Width", "Split", "SatMode")},
		{0xf5, "get_rig_info", hGetRigInfo, argNoVFO | argOut, a("RigInfo")},
		{0xf4, "get_vfo_list", hGetVFOList, argOut | argNoVFO, a("VFOs")},
		{0xf6, "get_modes", hGetModes, argOut | argNoVFO, a("Modes")},
		{0xf9, "get_clock", hGetClock, argNoVFO, a()},
		{0xf8, "set_clock", hSetClock, argIn | argNoVFO, a("local or utc or YYYY-MM-DDTHH:MM:SS.sss+ZZ or YYYY-MM-DDTHH:MM+ZZ")},
		{0xf1, "halt", hHalt, argNoVFO, a()},
		{0x8c, "pause", hPause, argIn | argNoVFO, a("Seconds")},
		{0x98, "password", hPassword, argIn | argNoVFO, a("Password")},
		{0xa0, "set_separator", hSetSeparator, argIn | argNoVFO, a("Separator")},
		{0xa1, "get_separator", hGetSeparator, argNoVFO, a("Separator")},
		{0xa2, "set_lock_mode", hSetLockMode, argIn | argNoVFO, a("Locked")},
		{0xa3, "get_lock_mode", hGetLockMode, argNoVFO, a("Locked")},
		{0xf7, "get_mode_bandwidths", hGetModeBandwidths, argIn | argNoVFO, a("Mode")},
		{0xa4, "send_raw", hSendRaw, argNoVFO | argIn1 | argIn2 | argOut3, a("Terminator", "Command", "Send raw answer")},
		{0xa5, "client_version", hClientVersion, argNoVFO | argIn1, a("Version", "Client version")},
		{0xa8, "hamlib_version", hHamlibVersion, argNoVFO, a()},
		{0xaa, "set_gpio", hSetGPIO, argNoVFO | argIn, a("GPIO#", "0/1")},
		{0xa9, "get_gpio", hGetGPIO, argNoVFO | argIn1 | argOut1, a("GPIO#", "0/1")},
		{0xac, "set_conf", hSetConf, argNoVFO | argIn, a("Token", "Token Value")},
		{0xad, "get_conf", hGetConf, argNoVFO | argIn1 | argOut2, a("Token", "Value")},
		{0xa7, "test", hTest, argNoVFO | argIn, a("routine")},
		{0xb0, "stream_caps", hStream, argOut | argNoVFO, a()},
		{0xb1, "stream_open", hStream, argIn1 | argIn2 | argIn3 | argOut | argNoVFO, a("Type", "Format", "Rate")},
		{0xb2, "stream_close", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xb3, "stream_status", hStream, argIn1 | argOut | argNoVFO, a("Stream ID")},
		{0xb4, "stream_pause", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xb5, "stream_resume", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xb6, "stream_mute", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xb7, "stream_unmute", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xb8, "stream_metadata_read", hStream, argIn1 | argOut | argNoVFO, a("Stream ID")},
		{0xb9, "stream_drain", hStream, argIn1 | argNoVFO, a("Stream ID")},
		{0xba, "stream_list", hStream, argOut | argNoVFO, a()},
	}
}

// findCmd is find_cmd_entry.
func findCmd(cmd byte) *cmdEntry {
	if cmd == 0 {
		return nil
	}
	for _, e := range table {
		if e.cmd == cmd {
			return e
		}
	}
	return nil
}

// parseArg is parse_arg: a long command name to its command byte (0 when
// unknown).
func parseArg(name string) byte {
	for _, e := range table {
		if e.name == name {
			return e.cmd
		}
	}
	return 0
}
