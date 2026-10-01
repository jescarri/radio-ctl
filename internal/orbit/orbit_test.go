package orbit

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// reference.json was produced by testdata-independent code: the official
// Vallado SGP4 port (python-sgp4 2.27, pure-Python path), Vallado's gstime,
// WGS-84 topocentric conversion, a numerically differentiated range rate and
// a 1-second brute-force horizon scan for passes. See testdata/README.
type reference struct {
	Station [3]float64 `json:"station"`
	Looks   []struct {
		Norad int       `json:"norad"`
		T     time.Time `json:"t"`
		Az    float64   `json:"az"`
		El    float64   `json:"el"`
		Range float64   `json:"range"`
		RR    float64   `json:"rr"`
	} `json:"looks"`
	Passes map[string][]struct {
		AOS time.Time `json:"aos"`
		TCA time.Time `json:"tca"`
		LOS time.Time `json:"los"`
		Max float64   `json:"max"`
	} `json:"passes"`
}

func loadSats(t *testing.T) map[int]*Sat {
	t.Helper()
	b, err := os.ReadFile("testdata/amateur.tle")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	out := map[int]*Sat{}
	for i := 0; i+2 < len(lines); i += 3 {
		s, err := Parse(lines[i], lines[i+1], lines[i+2])
		if err != nil {
			t.Fatalf("%s: %v", lines[i], err)
		}
		out[s.NoradID] = s
	}
	return out
}

func loadRef(t *testing.T) (reference, Station) {
	t.Helper()
	b, err := os.ReadFile("testdata/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref reference
	if err := json.Unmarshal(b, &ref); err != nil {
		t.Fatal(err)
	}
	return ref, Station{Lat: ref.Station[0], Lon: ref.Station[1], AltM: ref.Station[2]}
}

// Vallado's verification case 00005 (SGP4-VER.TLE / tcppver.out).
func TestVallado00005(t *testing.T) {
	s, err := Parse("", "1 00005U 58002B   00179.78495062  .00000023  00000-0  28098-4 0  4753",
		"2 00005  34.2682 348.7242 1859667 331.7664  19.3264 10.82419157413667")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ min, x, y, z, vx, vy, vz float64 }{
		{0, 7022.46529266, -1400.08296755, 0.03995155, 1.893841015, 6.405893759, 4.534807250},
		{360, -7154.03120202, -3783.17682504, -3536.19412294, 4.741887409, -4.151817765, -2.093935425},
		{720, -7134.59340119, 6531.68641334, 3260.27186483, -4.113793027, -2.911922039, -2.557327851},
	}
	for _, w := range want {
		e, err := s.tle.FindPosition(w.min)
		if err != nil {
			t.Fatal(err)
		}
		dp := math.Sqrt(sq(e.Position.X-w.x) + sq(e.Position.Y-w.y) + sq(e.Position.Z-w.z))
		dv := math.Sqrt(sq(e.Velocity.X-w.vx) + sq(e.Velocity.Y-w.vy) + sq(e.Velocity.Z-w.vz))
		if dp > 0.001 || dv > 1e-6 {
			t.Errorf("t=%v min: position off by %.6f km, velocity by %.9f km/s", w.min, dp, dv)
		}
	}
}

func sq(x float64) float64 { return x * x }

func TestLookMatchesReference(t *testing.T) {
	sats := loadSats(t)
	ref, st := loadRef(t)
	for _, r := range ref.Looks {
		l, err := sats[r.Norad].Look(st, r.T)
		if err != nil {
			t.Fatal(err)
		}
		daz := math.Abs(math.Mod(l.Az-r.Az+540, 360) - 180)
		if daz > 0.02 || math.Abs(l.El-r.El) > 0.02 || math.Abs(l.RangeKm-r.Range) > 0.5 || math.Abs(l.RangeRateKmS-r.RR) > 0.002 {
			t.Errorf("%d at %s: got az %.3f el %.3f range %.2f rr %.4f; want az %.3f el %.3f range %.2f rr %.4f",
				r.Norad, r.T, l.Az, l.El, l.RangeKm, l.RangeRateKmS, r.Az, r.El, r.Range, r.RR)
		}
	}
}

func TestPassesMatchReference(t *testing.T) {
	sats := loadSats(t)
	ref, st := loadRef(t)
	from := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	for norad, want := range ref.Passes {
		var id int
		json.Unmarshal([]byte(norad), &id)
		got, err := sats[id].Passes(st, from, from.Add(24*time.Hour), 0)
		if err != nil {
			t.Fatal(err)
		}
		// The reference only counts passes that rise and set within the day.
		if len(got) > 0 && got[0].InProgress {
			got = got[1:]
		}
		if len(got) > len(want) && got[len(got)-1].LOS.After(from.Add(24*time.Hour)) {
			got = got[:len(got)-1]
		}
		if len(got) != len(want) {
			t.Fatalf("%s: %d passes, want %d", norad, len(got), len(want))
		}
		for i, w := range want {
			g := got[i]
			if d := g.AOS.Sub(w.AOS).Abs(); d > 2*time.Second {
				t.Errorf("%s pass %d: AOS %s, want %s", norad, i, g.AOS, w.AOS)
			}
			if d := g.LOS.Sub(w.LOS).Abs(); d > 2*time.Second {
				t.Errorf("%s pass %d: LOS %s, want %s", norad, i, g.LOS, w.LOS)
			}
			if d := g.TCA.Sub(w.TCA).Abs(); d > 5*time.Second {
				t.Errorf("%s pass %d: TCA %s, want %s", norad, i, g.TCA, w.TCA)
			}
			if math.Abs(g.MaxEl-w.Max) > 0.05 {
				t.Errorf("%s pass %d: max el %.2f, want %.2f", norad, i, g.MaxEl, w.Max)
			}
		}
	}
}

func TestPassesMinElevationAndInProgress(t *testing.T) {
	sats := loadSats(t)
	_, st := loadRef(t)
	iss := sats[25544]
	from := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	all, _ := iss.Passes(st, from, from.Add(24*time.Hour), 0)
	high, _ := iss.Passes(st, from, from.Add(24*time.Hour), 30)
	if len(high) == 0 || len(high) >= len(all) {
		t.Fatalf("min elevation filter: %d of %d", len(high), len(all))
	}
	for _, p := range high {
		if p.MaxEl < 30 {
			t.Errorf("pass below 30°: %+v", p)
		}
	}
	mid := all[1].AOS.Add(time.Minute)
	ps, _ := iss.Passes(st, mid, mid.Add(time.Hour), 0)
	if len(ps) == 0 || !ps[0].InProgress || !ps[0].LOS.Equal(all[1].LOS) || !ps[0].AOS.Equal(all[1].AOS) {
		t.Fatalf("pass in progress: %+v", ps)
	}
}

func TestDoppler(t *testing.T) {
	// Approaching at 7 km/s: 435 MHz is heard ~10.2 kHz high.
	down := Doppler(435e6, -7)
	if d := down - 435e6; math.Abs(d-10157) > 2 {
		t.Fatalf("downlink shift %.1f Hz", d)
	}
	// To land on 145.9 MHz at the satellite the ground transmits low.
	up := UplinkFor(145.9e6, -7)
	if Doppler(up, 7) == 0 || math.Abs(up*(1+7/SpeedOfLight)-145.9e6) > 1 {
		t.Fatalf("uplink %.1f", up)
	}
	if up >= 145.9e6 {
		t.Fatalf("approaching uplink must be below nominal, got %.1f", up)
	}
}

func TestFootprint(t *testing.T) {
	// ISS at ~420 km sees ~20.3° of arc (~2260 km radius).
	if f := FootprintDeg(420); math.Abs(f-20.3) > 0.2 {
		t.Fatalf("footprint %.2f°", f)
	}
}

func TestDeepSpaceRefused(t *testing.T) {
	_, err := Parse("ES'HAIL 2", "1 43700U 18090A   26273.19007285  .00000146  00000+0  00000+0 0  9993",
		"2 43700   0.0163 241.6469 0001233 325.4250 256.1064  1.00271658 28732")
	if err != ErrDeepSpace {
		t.Fatalf("got %v", err)
	}
}

func TestParseText(t *testing.T) {
	b, _ := os.ReadFile("testdata/amateur.tle")
	lines := strings.Split(string(b), "\n")
	s, err := ParseText(strings.Join(lines[:3], "\r\n"))
	if err != nil || s.NoradID == 0 || s.Name == "" {
		t.Fatalf("%v %+v", err, s)
	}
	if _, err := ParseText(strings.Join(lines[1:3], "\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseText("hello"); err == nil {
		t.Fatal("garbage accepted")
	}
	broken := lines[1][:68] + string('0'+('9'-lines[1][68])%10) // wrong checksum
	if _, err := Parse("", broken, lines[2]); err == nil {
		t.Fatal("checksum not verified")
	}
}

func TestGrid(t *testing.T) {
	cases := []struct {
		lat, lon float64
		grid     string
	}{
		{19.4326, -99.1332, "EK09kk"},
		{51.5, -0.12, "IO91wm"},
		{-33.87, 151.21, "QF56od"},
	}
	for _, c := range cases {
		if g := Grid(c.lat, c.lon); g != c.grid {
			t.Errorf("Grid(%v,%v) = %s, want %s", c.lat, c.lon, g, c.grid)
		}
		lat, lon, err := ParseGrid(c.grid)
		if err != nil || math.Abs(lat-c.lat) > 1.0/24 || math.Abs(lon-c.lon) > 2.0/24 {
			t.Errorf("ParseGrid(%s) = %v,%v,%v", c.grid, lat, lon, err)
		}
	}
	if lat, lon, err := ParseGrid("ek09"); err != nil || lat != 19.5 || lon != -99 {
		t.Errorf("4-char: %v %v %v", lat, lon, err)
	}
	for _, bad := range []string{"", "EK0", "ZZ99", "EK09zz", "EK09kk9"} {
		if _, _, err := ParseGrid(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestStationValidate(t *testing.T) {
	if (Station{Lat: 91}).Validate() == nil || (Station{Lon: -181}).Validate() == nil || (Station{AltM: 1e5}).Validate() == nil {
		t.Fatal("bad station accepted")
	}
	if err := (Station{Lat: 19.4, Lon: -99.1, AltM: 2240}).Validate(); err != nil {
		t.Fatal(err)
	}
}

// sgp4 reads sidereal time from calendar fields: local times must give the
// same answer as UTC (the daemon's clock is local).
func TestLookIsTimeZoneIndependent(t *testing.T) {
	sats := loadSats(t)
	_, st := loadRef(t)
	utc := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	pdt := utc.In(time.FixedZone("PDT", -7*3600))
	a, _ := sats[44909].Look(st, utc)
	b, _ := sats[44909].Look(st, pdt)
	if math.Abs(a.Az-b.Az) > 1e-9 || math.Abs(a.El-b.El) > 1e-9 || math.Abs(a.RangeRateKmS-b.RangeRateKmS) > 1e-12 {
		t.Fatalf("UTC %+v vs PDT %+v", a, b)
	}
	pu, _ := sats[44909].Passes(st, utc, utc.Add(6*time.Hour), 0)
	pp, _ := sats[44909].Passes(st, pdt, pdt.Add(6*time.Hour), 0)
	if len(pu) != len(pp) || !pu[0].AOS.Equal(pp[0].AOS) {
		t.Fatalf("passes differ: %+v vs %+v", pu, pp)
	}
}
