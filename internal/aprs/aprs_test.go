package aprs

import (
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Position-bearing vectors, checked against Direwolf's decode_aprs when it is
// installed (the oracle), and against the expected values below always.
var posVectors = []struct {
	line             string
	lat, lon         float64
	kmh              float64 // 0 = none
	course           int
	altM             float64 // 0 = none
	typ, table, code string
}{
	{"N0CALL>APRS:!4903.50N/07201.75W-Test 001234", 49.058333, -72.029167, 0, 0, 0, TypePosition, "/", "-"},
	{"N0CALL>APRS:=4916.00N/12300.00W>088/036/A=000300 mobile", 49.266667, -123.0, 66.7, 88, 91.44, TypePosition, "/", ">"},
	{"N0CALL>APRS:@092345z4903.50N/07201.75W>088/036", 49.058333, -72.029167, 66.7, 88, 0, TypePosition, "/", ">"},
	{"N0CALL>APRS:@092345z/5L!!<*e7>7P[", 49.5, -72.750004, 66.6, 88, 0, TypePosition, "/", ">"},
	{"N0CALL>APRS:!/5L!!<*e7OS]S", 49.5, -72.750004, 0, 0, 3049.4, TypePosition, "/", "O"},
	{"N0CALL>S32U6T:`(_fn\"Oj/]\"4-}=", 33.427333, -12.129, 37.0, 251, 22, TypeMicE, "/", "j"},
	{"N0CALL>APRS:;LEADER   *092345z4903.50N/07201.75W>088/036", 49.058333, -72.029167, 66.7, 88, 0, TypeObject, "/", ">"},
	{"N0CALL>APRS:)AID #2!4903.50N/07201.75WA", 49.058333, -72.029167, 0, 0, 0, TypeItem, "/", "A"},
	{"N0CALL>APRS:!49  .  N/072  .  W-", 49.5, -72.5, 0, 0, 0, TypePosition, "/", "-"},
	{"N0CALL>APRS:=3343.30S\\15112.25E&PHG5132 igate", -33.721667, 151.204167, 0, 0, 0, TypePosition, "\\", "&"},
	{"N0CALL>APRS:$GPRMC,063909,A,3349.4302,N,11700.3721,W,43.022,89.3,291099,13.6,E*52", 33.823837, -117.006202, 79.7, 89, 0, TypeNMEA, "/", "/"},
}

func TestPositions(t *testing.T) {
	for _, v := range posVectors {
		p, err := Parse(v.line)
		if err != nil {
			t.Fatalf("%s: %v", v.line, err)
		}
		if p.Error != "" || p.Position == nil {
			t.Fatalf("%s: %+v", v.line, p)
		}
		if p.Type != v.typ || p.SymbolTable != v.table || p.SymbolCode != v.code {
			t.Errorf("%s: type %s symbol %s%s", v.line, p.Type, p.SymbolTable, p.SymbolCode)
		}
		if math.Abs(p.Position.Lat-v.lat) > 1e-4 || math.Abs(p.Position.Lon-v.lon) > 1e-4 {
			t.Errorf("%s: %.6f %.6f want %.6f %.6f", v.line, p.Position.Lat, p.Position.Lon, v.lat, v.lon)
		}
		if v.kmh != 0 && (p.SpeedKmh == nil || math.Abs(*p.SpeedKmh-v.kmh) > 1.5 || *p.CourseDeg != v.course) {
			t.Errorf("%s: speed %v course %v", v.line, p.SpeedKmh, p.CourseDeg)
		}
		if v.altM != 0 && (p.AltitudeM == nil || math.Abs(*p.AltitudeM-v.altM) > 0.01*v.altM+1) {
			t.Errorf("%s: altitude %v", v.line, p.AltitudeM)
		}
	}
}

var dwPos = regexp.MustCompile(`([NS]) (\d+) ([\d.]+), ([EW]) (\d+) ([\d.]+)(?:, (\d+) km/h[^,]*)?(?:, course (\d+))?(?:, alt (-?\d+) m)?`)

// TestOracle cross-checks every vector with decode_aprs.
func TestOracle(t *testing.T) {
	if _, err := exec.LookPath("decode_aprs"); err != nil {
		t.Skip("decode_aprs (direwolf) not installed")
	}
	for _, v := range posVectors {
		cmd := exec.Command("decode_aprs")
		cmd.Stdin = strings.NewReader(v.line + "\n")
		out, _ := cmd.CombinedOutput()
		m := dwPos.FindStringSubmatch(regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(string(out), ""))
		if m == nil {
			t.Errorf("%s: decode_aprs found no position:\n%s", v.line, out)
			continue
		}
		coord := func(h, d, mi string) float64 {
			dd, _ := strconv.ParseFloat(d, 64)
			mm, _ := strconv.ParseFloat(mi, 64)
			x := dd + mm/60
			if h == "S" || h == "W" {
				x = -x
			}
			return x
		}
		lat, lon := coord(m[1], m[2], m[3]), coord(m[4], m[5], m[6])
		p, _ := Parse(v.line)
		// Ambiguous positions: decode_aprs reports the corner, we the centre.
		tol := 1e-4
		if p.Position.Ambiguity > 0 {
			tol = 1
		}
		if math.Abs(p.Position.Lat-lat) > tol || math.Abs(p.Position.Lon-lon) > tol {
			t.Errorf("%s: ours %.5f,%.5f decode_aprs %.5f,%.5f", v.line, p.Position.Lat, p.Position.Lon, lat, lon)
		}
		if m[7] != "" && p.SpeedKmh != nil {
			k, _ := strconv.ParseFloat(m[7], 64)
			if math.Abs(k-*p.SpeedKmh) > 1.5 {
				t.Errorf("%s: speed ours %.1f decode_aprs %v", v.line, *p.SpeedKmh, k)
			}
		}
		if m[8] != "" && p.CourseDeg != nil {
			if c, _ := strconv.Atoi(m[8]); c != *p.CourseDeg {
				t.Errorf("%s: course ours %d decode_aprs %d", v.line, *p.CourseDeg, c)
			}
		}
		if m[9] != "" && p.AltitudeM != nil {
			a, _ := strconv.ParseFloat(m[9], 64)
			if math.Abs(a-*p.AltitudeM) > 2+0.01*math.Abs(a) {
				t.Errorf("%s: altitude ours %.1f decode_aprs %v", v.line, *p.AltitudeM, a)
			}
		}
	}
}

func TestMicEStatus(t *testing.T) {
	p, _ := Parse("N0CALL>S32U6T:`(_fn\"Oj/]\"4-}=")
	if p.MicEStatus != "Returning" {
		t.Fatalf("status %q", p.MicEStatus)
	}
}

func TestMessages(t *testing.T) {
	cases := []struct {
		line string
		want Message
	}{
		{"N0CALL>APRS::W1AW     :Hello there{001", Message{Addressee: "W1AW", Kind: MsgText, Text: "Hello there", ID: "001"}},
		{"N0CALL>APRS::W1AW     :ack001", Message{Addressee: "W1AW", Kind: MsgAck, ID: "001"}},
		{"N0CALL>APRS::W1AW-9   :rej7", Message{Addressee: "W1AW-9", Kind: MsgRej, ID: "7"}},
		{"N0CALL>APRS::W1AW     :no id", Message{Addressee: "W1AW", Kind: MsgText, Text: "no id"}},
		{"N0CALL>APRS::W1AW     :reply{MM}AA", Message{Addressee: "W1AW", Kind: MsgText, Text: "reply", ID: "MM", ReplyAck: "AA"}},
		{"N0CALL>APRS::BLN1     :Net tonight", Message{Addressee: "BLN1", Kind: MsgBulletin, Text: "Net tonight"}},
		{"N0CALL>APRS::BLNA     :Hamfest", Message{Addressee: "BLNA", Kind: MsgAnnouncement, Text: "Hamfest"}},
		{"N0CALL>APRS::N0CALL   :PARM.Volts,Temp", Message{Addressee: "N0CALL", Kind: MsgTelemetryDef, Text: "PARM.Volts,Temp"}},
		{"N0CALL>APRS::W1AW     :acknowledged that", Message{Addressee: "W1AW", Kind: MsgText, Text: "acknowledged that"}},
	}
	for _, c := range cases {
		p, err := Parse(c.line)
		if err != nil || p.Type != TypeMessage || p.Message == nil || *p.Message != c.want {
			t.Errorf("%s: %+v %v", c.line, p.Message, err)
		}
	}
}

func TestWeatherTelemetryStatusThirdParty(t *testing.T) {
	p, _ := Parse("N0CALL>APRS:_10090556c220s004g005t077r000p000P000h50b09900wRSW")
	w := p.Weather
	if p.Type != TypeWeather || w == nil || *w.WindDir != 220 || math.Abs(*w.TempC-25) > 0.01 || *w.Humidity != 50 ||
		math.Abs(*w.PressureHPa-990) > 0.01 || math.Abs(*w.GustKmh-8.05) > 0.01 || *w.RainHourMm != 0 {
		t.Fatalf("weather %+v", w)
	}
	p, _ = Parse("N0CALL>APRS:!4903.50N/07201.75W_220/004g005t-07r001h00b10132")
	if p.Weather == nil || math.Abs(*p.Weather.TempC-(-21.67)) > 0.01 || *p.Weather.Humidity != 100 || *p.Weather.WindDir != 220 {
		t.Fatalf("position weather %+v", p.Weather)
	}
	p, _ = Parse("N0CALL>APRS:T#005,199,000,255,073,123,01101001")
	if p.Type != TypeTelemetry || p.Telemetry.Seq != "005" || len(p.Telemetry.Analog) != 5 || p.Telemetry.Analog[4] != 123 || p.Telemetry.Digital != "01101001" {
		t.Fatalf("telemetry %+v", p.Telemetry)
	}
	p, _ = Parse("N0CALL>APRS:>092345zNet control")
	if p.Type != TypeStatus || p.Status != "Net control" || p.Timestamp != "092345z" {
		t.Fatalf("status %+v", p)
	}
	p, _ = Parse("N0CALL>APRS:}W1AW>APRS,TCPIP,N0CALL*::T2CANADA :hi{3")
	if p.ThirdParty == nil || p.ThirdParty.Src != "W1AW" || p.Type != TypeMessage || p.ThirdParty.Message.Addressee != "T2CANADA" || p.Reporter() != "W1AW" {
		t.Fatalf("third party %+v", p.ThirdParty)
	}
	p, _ = Parse("N0CALL>APRS:;LEADER   _092345z4903.50N/07201.75W>")
	if !p.Killed || p.Reporter() != "LEADER" {
		t.Fatalf("killed object %+v", p)
	}
}

func TestBuilders(t *testing.T) {
	s, err := MessageInfo("w1aw", "Hello", "12")
	if err != nil || s != ":W1AW     :Hello{12" {
		t.Fatalf("%q %v", s, err)
	}
	if _, err := MessageInfo("W1AW", strings.Repeat("x", 68), "1"); err == nil {
		t.Fatal("long text accepted")
	}
	if _, err := MessageInfo("W1AW", "a{b", "1"); err == nil {
		t.Fatal("{ accepted")
	}
	if AckInfo("W1AW", "12") != ":W1AW     :ack12" {
		t.Fatal(AckInfo("W1AW", "12"))
	}
	pos, err := PositionInfo(49.266667, -123.0, '/', '-', true, "radio-ctl")
	if err != nil || pos != "=4916.00N/12300.00W-radio-ctl" {
		t.Fatalf("%q %v", pos, err)
	}
	// Round-trip through the parser.
	p, _ := Parse("N0CALL>" + ToCall + ":" + pos)
	if math.Abs(p.Position.Lat-49.266667) > 1e-4 || !p.Messaging || p.Comment != "radio-ctl" {
		t.Fatalf("%+v", p)
	}
	if pos, _ := PositionInfo(-0.99999, 179.99999, '/', '-', false, ""); !strings.HasPrefix(pos, "!0059.99S/17959.99E") {
		t.Fatalf("rounding %q", pos)
	}
}

func TestGarbageDoesNotPanic(t *testing.T) {
	for _, info := range []string{"!", "=49", "@1234", "`", ";X", ")", ":", ":W1AW", "_1", "T#", "$GPRMC", "}", "}garbage", "!4903.50X/07201.75W-",
		"`\x7f\x7f\x7f\x7f\x7f\x7f\x7f\x7f", "!\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff"} {
		p, err := Parse("N0CALL>S32U6T:" + info)
		if err != nil {
			t.Fatalf("%q: %v", info, err)
		}
		_ = p
	}
}
