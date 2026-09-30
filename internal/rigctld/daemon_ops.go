package rigctld

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
)

// Daemon-level commands (rigctld additions to the rigctl grammar). Upstream
// keeps some of their state in process-wide statics (lock mode, separator,
// chk_vfo_executed) and some per connection (vfo_opt, password); the Server
// and conn types mirror that split.

func hChkVFO(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%d\n", boolInt(c.conn.vfoOpt))
	c.srv.chkVFOExecuted.Store(true)
	return rOK
}

func hSetVFOOpt(c *call) int {
	v, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	c.conn.vfoOpt = v != 0
	return rOK
}

func hGetVFOInfo(c *call) int {
	if c.a1 == "?" {
		c.printf("%s\n", vfoList)
		return rOK
	}
	v := rig.ParseVFO(c.a1)
	var retErr error
	hz, err := c.s.GetFreq(v)
	if err != nil {
		retErr = err
	}
	m, w := rig.ModeNone, 0
	if retErr == nil {
		if m, w, err = c.s.GetMode(v); err != nil {
			retErr = err
		}
	}
	split, _ := c.srv.rig.GetSplitVFO()
	sat := 0
	if c.srv.rig.Snapshot().SatMode {
		sat = 1
	}
	modeStr := rig.ModeName(m)
	if modeStr == "" {
		modeStr = "None"
	}
	if c.ext() {
		c.field(c.e.argName(2), strconv.FormatUint(hz, 10))
		c.field(c.e.argName(3), modeStr)
		c.field(c.e.argName(4), strconv.Itoa(w))
		c.field(c.e.argName(5), strconv.Itoa(int(split)))
		c.field(c.e.argName(6), strconv.Itoa(sat))
	} else {
		sp := string(c.sep())
		c.printf("%d%s%s%s%d%s%d%s%d\n", hz, sp, modeStr, sp, w, sp, int(split), sp, sat)
	}
	if retErr != nil {
		return rc(retErr)
	}
	return rOK
}

// hGetRigInfo is rig_get_rig_info: VFO A is read, VFO B comes from the cache
// (no VFO swapping on a non-targetable rig), then a CRC32 of the text.
func hGetRigInfo(c *call) int {
	snap := c.srv.rig.Snapshot()
	vfoA, vfoB := rig.VFOA, rig.VFOB
	if snap.SatMode {
		vfoA, vfoB = rig.VFOMain, rig.VFOSub
	}
	hzA, err := c.s.GetFreq(vfoA)
	if err != nil {
		return rc(err)
	}
	mA, wA, err := c.s.GetMode(vfoA)
	if err != nil {
		return rc(err)
	}
	snap = c.srv.rig.Snapshot()
	b := snap.VFOs[vfoB.String()]
	modeA, modeB := rig.ModeName(mA), b.Mode
	if modeA == "" {
		modeA = "None"
	}
	if modeB == "" {
		modeB = "None"
	}
	split := 0
	if snap.Split {
		split = 1
	}
	sat := 0
	if snap.SatMode {
		sat = 1
	}
	txa, txb := boolInt(split == 0), boolInt(split == 1)
	resp := fmt.Sprintf("VFO=%s Freq=%d Mode=%s Width=%d RX=%d TX=%d\nVFO=%s Freq=%d Mode=%s Width=%d RX=%d TX=%d\nSplit=%d SatMode=%d\nRig=%s\nApp=%s\nVersion=20241103 1.1.0\nModel=%d\n",
		vfoA, hzA, modeA, wA, 1, txa, vfoB, b.FreqHz, modeB, b.WidthHz, 0, txb,
		split, sat, "IC-910", c.conn.clientVersion, rig.Model)
	resp += fmt.Sprintf("CRC=0x%08x\n", crc32.ChecksumIEEE([]byte(resp)))
	c.printf("%s\n", resp)
	return rOK
}

func hGetVFOList(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%s%c\n", vfoList, byte(boolInt(c.ext())))
	return rOK
}

// modeBandwidths is rig_passband_normal/narrow/wide for each mode in bit
// order, as upstream prints them for this rig.
var modeBandwidths = []struct {
	mode                 string
	normal, narrow, wide int
}{
	{"CW", 2300, 600, 0},
	{"USB", 2300, 0, 0},
	{"LSB", 2300, 0, 0},
	{"FM", 15000, 6000, 0},
	{"CWR", 2300, 0, 0},
}

func hGetModes(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%s%c", "CW USB LSB FM", byte(boolInt(c.ext())))
	c.printf("\nBandwidths:")
	for _, m := range modeBandwidths {
		c.printf("\n\t%s\tNormal: %s,\t", m.mode, sprintfFreq(float64(m.normal)))
		c.printf("Narrow: %s,\t", sprintfFreq(float64(m.narrow)))
		c.printf("Wide: %s", sprintfFreq(float64(m.wide)))
	}
	return rOK
}

func hGetModeBandwidths(c *call) int {
	for _, m := range modeBandwidths {
		if m.mode != c.a1 {
			continue
		}
		c.printf("Mode=%s\n", m.mode)
		c.printf("Normal=%dHz\n", m.normal)
		c.printf("Narrow=%dHz\n", m.narrow)
		c.printf("Wide=%dHz", m.wide)
	}
	return rOK
}

// The IC-910 has no clock: upstream prints the zeroed struct and ENIMPL.
func hGetClock(c *call) int {
	c.printf("0000-00-00T00:00:00.000+00:00\n")
	return rENIMPL
}

func hSetClock(c *call) int {
	a := strings.ToLower(c.a1)
	if a != "local" && a != "utc" {
		if _, err := time.Parse("2006-01-02T15:04:05", strings.SplitN(c.a1, ".", 2)[0]); err != nil {
			if _, err2 := time.Parse("2006-01-02T15:04", c.a1[:min(len(c.a1), 16)]); err2 != nil {
				return rEINVAL
			}
		}
	}
	return rENIMPL
}

// hHalt: upstream exit(0)s the daemon without replying.
func hHalt(c *call) int {
	c.conn.halt = true
	if c.srv.cfg.OnHalt != nil {
		go c.srv.cfg.OnHalt()
	}
	return rOK
}

func hPause(c *call) int {
	secs, ok := scanUint(c.a1)
	if !ok {
		return rEINVAL
	}
	if secs > 3600 {
		secs = 3600
	}
	time.Sleep(time.Duration(secs) * time.Second)
	return rOK
}

// hPassword checks the MD5 hex digest of the configured secret in constant
// time (rigctld_password_check). A wrong password is EPROTO, as upstream.
func hPassword(c *call) int {
	if c.srv.cfg.Password == "" {
		c.conn.authed = true
		return rOK
	}
	sum := md5.Sum([]byte(c.srv.cfg.Password))
	want := hex.EncodeToString(sum[:])
	got := c.a1
	if len(got) > 32 {
		got = got[:32]
	}
	ok := subtle.ConstantTimeCompare([]byte(strings.ToLower(got)), []byte(want)) == 1
	c.conn.authed = ok
	if !ok {
		return rEPROTO
	}
	return rOK
}

func hSetSeparator(c *call) int {
	if c.a1 == "" {
		return rEINVAL
	}
	c.srv.separator.Store(uint32(c.a1[0]))
	return rOK
}

func hGetSeparator(c *call) int {
	c.label(c.e.argName(1))
	c.printf("0x%x\n", c.srv.separator.Load())
	return rOK
}

func hSetLockMode(c *call) int {
	v, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	c.srv.lock.Store(v != 0)
	return rOK
}

func hGetLockMode(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%d\n", boolInt(c.srv.lock.Load()))
	return rOK
}

func hSetTwiddle(c *call) int {
	v, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	c.srv.twiddle.Store(int64(v))
	return rOK
}

func hGetTwiddle(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%d\n", c.srv.twiddle.Load())
	return rOK
}

func hUplink(c *call) int {
	if _, ok := scanInt(c.a1); !ok {
		return rEINVAL
	}
	return rOK
}

// Hamlib's cache is replaced by radio-ctl's authoritative state engine; the
// timeout is accepted and reported so clients that tune it keep working.
func hSetCache(c *call) int {
	v, ok := scanInt(c.a1)
	if !ok {
		return rEINVAL
	}
	c.srv.cacheMS.Store(int64(v))
	return rOK
}

func hGetCache(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%d\n", c.srv.cacheMS.Load())
	return rOK
}

func hClientVersion(c *call) int {
	c.label(c.e.argName(1))
	c.printf("%s%c", c.a1, c.sep())
	c.conn.clientVersion = c.a1
	return rOK
}

func hHamlibVersion(c *call) int {
	c.printf("rigctl(d), %s\n\n", HamlibVersion)
	c.printf("%s\n", copyright)
	return rOK
}

func gpioArg(s string) (int, bool) {
	if strings.HasPrefix(s, "GPIO") {
		return scanInt(s[4:])
	}
	return scanInt(s)
}

// There is no CM108 GPIO on a CI-V serial link; upstream simulates it.
func hSetGPIO(c *call) int {
	if _, ok := gpioArg(c.a1); !ok {
		return rEINVAL
	}
	if _, ok := scanInt(c.a2); !ok {
		return rEINVAL
	}
	return rOK
}

func hGetGPIO(c *call) int {
	if _, ok := gpioArg(c.a1); !ok {
		return rEINVAL
	}
	c.label(c.e.argName(2))
	c.printf("%d (simulated)\n", 1)
	return rOK
}

// conf exposes the port settings the daemon was started with.
func (s *Server) confValue(token string) (string, bool) {
	switch token {
	case "rig_pathname":
		return s.cfg.devicePath(), true
	case "serial_speed":
		return strconv.Itoa(s.cfg.baud()), true
	case "timeout":
		return "1000", true
	case "retry":
		return "3", true
	case "write_delay", "post_write_delay":
		return "0", true
	case "civaddr":
		return "96", true
	case "data_bits":
		return "8", true
	case "stop_bits":
		return "1", true
	case "serial_parity":
		return "None", true
	case "serial_handshake":
		return "None", true
	}
	return "", false
}

func hGetConf(c *call) int {
	if c.a1 == "" || c.a1[0] == '?' {
		for _, t := range []string{"rig_pathname", "serial_speed", "timeout", "retry", "civaddr"} {
			v, _ := c.srv.confValue(t)
			c.printf("%s: \"%s\"\n", t, v)
		}
		return rOK
	}
	v, ok := c.srv.confValue(c.a1)
	if !ok {
		return rEINVAL
	}
	c.printf("%s=%s\n", c.a1, v)
	return rOK
}

// set_conf accepts the known tokens; the link parameters are fixed at daemon
// start, so the value is not applied.
func hSetConf(c *call) int {
	if len(c.a1) > 0 && c.a1[0] == '?' {
		return hGetConf(c)
	}
	if _, ok := c.srv.confValue(c.a1); !ok {
		return rEINVAL
	}
	return rOK
}

// \test cw would key the transmitter with a CW test; the IC-910 backend has
// no send_morse, so upstream does nothing — and so do we.
func hTest(c *call) int {
	if c.a1 == "?" {
		c.printf("cw\n")
	}
	return rOK
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
