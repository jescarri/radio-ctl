package satdb

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// Workability of a transmitter on the IC-910.
const (
	Duplex  = "duplex"  // uplink and downlink both in IC-910 bands, on different bands
	Simplex = "simplex" // single-channel uplink and downlink on the same band (half duplex: ISS APRS)
	RXOnly  = "rx"      // downlink in an IC-910 band (listen only)
)

// Workable reports how the IC-910 can use a transmitter: Duplex, Simplex,
// RXOnly or "".
func Workable(t store.CatalogTransmitter) string {
	if t.DownlinkLow == 0 || !rig.InRxRange(t.DownlinkLow) {
		return ""
	}
	if t.UplinkLow != 0 && rig.InRxRange(t.UplinkLow) {
		if bandName(t.UplinkLow) != bandName(t.DownlinkLow) {
			return Duplex
		}
		// Same band: one receiver works it half duplex, but only a single
		// FM-style channel (a same-band linear passband needs two receivers).
		single := (t.UplinkHigh == 0 || t.UplinkHigh == t.UplinkLow) && (t.DownlinkHigh == 0 || t.DownlinkHigh == t.DownlinkLow)
		if single && radioMode(t.Mode) == "FM" {
			return Simplex
		}
	}
	return RXOnly
}

// Transmits reports whether a workability lets the IC-910 transmit.
func Transmits(w string) bool { return w == Duplex || w == Simplex }

// Bands are the amateur bands the catalog can be filtered by.
var Bands = []struct {
	Name   string
	Lo, Hi uint64
}{
	{"10m", 28_000_000, 29_700_000},
	{"2m", 144_000_000, 148_000_000},
	{"70cm", 420_000_000, 450_000_000},
	{"23cm", 1_240_000_000, 1_300_000_000},
	{"13cm", 2_300_000_000, 2_450_000_000},
	{"3cm", 10_000_000_000, 10_500_000_000},
}

func bandName(hz uint64) string {
	for _, b := range Bands {
		if hz >= b.Lo && hz <= b.Hi {
			return b.Name
		}
	}
	return ""
}

// ModeClass groups SatNOGS modes for filtering: fm, ssb, cw or data.
func ModeClass(mode string) string {
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "FM", "FMN":
		return "fm"
	case "USB", "LSB", "SSB":
		return "ssb"
	case "CW":
		return "cw"
	case "":
		return ""
	}
	return "data"
}

// radioMode maps a SatNOGS mode to the IC-910 mode used to work it. Data
// modes run over FM (AFSK/FSK/GMSK packet) or SSB (BPSK and other PSK);
// "" means the IC-910 cannot demodulate it usefully.
func radioMode(mode string) string {
	m := strings.ToUpper(strings.TrimSpace(mode))
	switch m {
	case "FM", "FMN", "AFSK", "APRS", "FSK", "GFSK", "GMSK", "SSTV", "AFSK SSTV", "FSK AX.25 G3RUH", "AFSK TUBIX10":
		return "FM"
	case "USB", "SSB", "BPSK", "QPSK", "PSK", "PSK31", "DSTAR", "FT8":
		return "USB"
	case "LSB":
		return "LSB"
	case "CW":
		return "CW"
	}
	switch {
	case strings.Contains(m, "AFSK"), strings.Contains(m, "GMSK"), strings.Contains(m, "FSK"):
		return "FM"
	case strings.Contains(m, "BPSK"):
		return "USB"
	}
	return ""
}

var (
	// "CTCSS 67.0 Hz", "(PL 88.5Hz)", "tone 141.3", and "67.0 PL", "67 Hz CTCSS".
	toneRe        = regexp.MustCompile(`(?i)(?:ctcss|\bpl\b|\btone\b)\D{0,6}?(\d{2,3}(?:\.\d)?)(?:\s*hz)?\b`)
	toneAfterRe   = regexp.MustCompile(`(?i)\b(\d{2,3}(?:\.\d)?)\s*(?:hz\s*)?(?:ctcss|pl\b|tone\b)`)
	noToneRe      = regexp.MustCompile(`(?i)\bno\s+(?:ctcss|pl|tone)\b|\bwithout\s+(?:ctcss|pl|tone)\b|\bctcss\s*(?:off|none)\b`)
	designationRe = regexp.MustCompile(`\b([A-Z]{2,3}-\d{1,3}[A-Z]?)\b`)
	nameBadRe     = regexp.MustCompile(`[^A-Za-z0-9 ._()+,&\-]+`)
	spacesRe      = regexp.MustCompile(`\s+`)
)

// ToneOf extracts a CTCSS tone from a SatNOGS description ("CTCSS 67.0 Hz",
// "(PL 88.5Hz)", "67.0 PL"); 0 when none is stated or the number is not a
// standard CTCSS tone.
func ToneOf(desc string) float64 {
	for _, re := range []*regexp.Regexp{toneRe, toneAfterRe} {
		for _, m := range re.FindAllStringSubmatch(desc, -1) {
			hz, err := strconv.ParseFloat(m[1], 64)
			if err != nil {
				continue
			}
			t := int(math.Round(hz * 10))
			for _, v := range rig.CTCSSTones {
				if v == t {
					return float64(t) / 10
				}
			}
		}
	}
	return 0
}

// NoTone reports whether a SatNOGS description states that no tone is used
// ("no CTCSS any longer").
func NoTone(desc string) bool { return noToneRe.MatchString(desc) }

// Designation returns the OSCAR-style designation (AO-91, SO-50, RS-44) from
// the satellite's names, or "".
func Designation(c store.CatalogSatellite) string {
	for _, s := range []string{c.Names, c.Name} {
		if m := designationRe.FindStringSubmatch(strings.ToUpper(s)); m != nil {
			return m[1]
		}
	}
	return ""
}

// cleanName makes s a valid store name (letters, digits, space, - _ . ( ) + , &).
func cleanName(s string) string {
	s = strings.ReplaceAll(s, "/", "-")
	s = nameBadRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spacesRe.ReplaceAllString(s, " "))
	if len(s) > 64 {
		s = strings.TrimSpace(s[:64])
	}
	return s
}

// SatelliteName is the name a catalog satellite gets in "my satellites":
// its designation when it has one ("AO-91"), else its SatNOGS name.
func SatelliteName(c store.CatalogSatellite) string {
	if d := Designation(c); d != "" {
		return d
	}
	if n := cleanName(c.Name); n != "" {
		return n
	}
	return fmt.Sprintf("NORAD %d", c.NoradID)
}

func drifted(hz uint64, ppb int64) uint64 {
	if hz == 0 || ppb == 0 {
		return hz
	}
	return uint64(math.Round(float64(hz) * (1 + float64(ppb)/1e9)))
}

func opposite(mode string) string {
	switch mode {
	case "USB":
		return "LSB"
	case "LSB":
		return "USB"
	}
	return mode
}

// ToTransponder converts a duplex-workable transmitter into an IC-910
// transponder. The downlink drift SatNOGS records (in ppb) is applied.
func ToTransponder(t store.CatalogTransmitter) (store.Transponder, error) {
	w := Workable(t)
	if !Transmits(w) {
		return store.Transponder{}, fmt.Errorf("not workable on the IC-910 (needs uplink and downlink on two of 2 m, 70 cm, 23 cm)")
	}
	down := radioMode(t.Mode)
	if down == "" {
		return store.Transponder{}, fmt.Errorf("mode %q is not supported by the IC-910", t.Mode)
	}
	tp := store.Transponder{
		Name:          cleanName(t.Description),
		UplinkLowHz:   t.UplinkLow,
		DownlinkLowHz: drifted(t.DownlinkLow, t.DownlinkDrift),
		DownlinkMode:  down,
		ToneHz:        ToneOf(t.Description),
		SatnogsUUID:   t.UUID,
		Notes:         strings.TrimSpace(t.Description),
	}
	if tp.ToneHz != 0 || NoTone(t.Description) {
		tp.ToneSource = store.ToneFromSatnogs
	}
	if tp.Name == "" {
		tp.Name = strings.ToUpper(ModeClass(t.Mode))
	}
	linear := t.Type == "Transponder" && t.DownlinkHigh > t.DownlinkLow && t.UplinkHigh > t.UplinkLow
	if linear {
		tp.Type = store.TypeLinear
		if t.Invert {
			tp.Type = store.TypeLinearInverting
		}
		tp.UplinkHighHz = t.UplinkHigh
		tp.DownlinkHighHz = drifted(t.DownlinkHigh, t.DownlinkDrift)
		tp.UplinkMode = radioMode(t.UplinkMode)
		if tp.UplinkMode == "" {
			tp.UplinkMode = down
			if t.Invert {
				tp.UplinkMode = opposite(down)
			}
		}
	} else if w == Simplex {
		tp.Type, tp.UplinkMode, tp.DownlinkMode = store.TypeSimplex, "FM", "FM"
	} else {
		tp.Type = store.TypeFM
		tp.UplinkMode = radioMode(t.UplinkMode)
		if tp.UplinkMode == "" {
			tp.UplinkMode = down
		}
	}
	if ModeClass(t.Mode) == "data" {
		tp.Notes = strings.TrimSpace(fmt.Sprintf("%s (data: %s)", tp.Notes, t.Mode))
	}
	if err := tp.Normalize(); err != nil {
		return tp, err
	}
	return tp, nil
}

// ToBeacon converts a listen-only transmitter (beacon, telemetry, a
// same-band digipeater) into a receive-only transponder.
func ToBeacon(t store.CatalogTransmitter) (store.Transponder, error) {
	if Workable(t) == "" {
		return store.Transponder{}, fmt.Errorf("not receivable on the IC-910")
	}
	down := radioMode(t.Mode)
	if down == "" {
		return store.Transponder{}, fmt.Errorf("mode %q is not supported by the IC-910", t.Mode)
	}
	tp := store.Transponder{
		Name: cleanName(t.Description), Type: store.TypeBeacon, DownlinkLowHz: drifted(t.DownlinkLow, t.DownlinkDrift),
		DownlinkMode: down, SatnogsUUID: t.UUID, Notes: strings.TrimSpace(t.Description),
	}
	if tp.Name == "" {
		tp.Name = "Beacon"
	}
	if ModeClass(t.Mode) == "data" {
		label := t.Mode
		if t.Baud > 0 {
			label = fmt.Sprintf("%s %g Bd", t.Mode, t.Baud)
		}
		tp.Notes = strings.TrimSpace(fmt.Sprintf("%s (data: %s)", tp.Notes, label))
	}
	return tp, tp.Normalize()
}

// ToSatellite builds a "my satellites" entry from a catalog satellite: every
// alive, active transmitter the IC-910 can work becomes a transponder, and
// every one it can only listen to (beacons, telemetry) a receive-only
// "beacon" after them. skipped explains what could not be converted.
func ToSatellite(c store.CatalogSatellite) (sat store.Satellite, skipped []string) {
	sat = store.Satellite{
		Name: SatelliteName(c), NoradID: c.NoradID, Status: "active", Source: store.SourceSatnogs,
		Transponders: []store.Transponder{},
	}
	var aka []string
	for _, n := range []string{c.Name, c.Names} {
		n = strings.TrimSpace(spacesRe.ReplaceAllString(n, " "))
		if n != "" && !strings.EqualFold(n, sat.Name) {
			aka = append(aka, n)
		}
	}
	sat.Notes = "From SatNOGS DB"
	if len(aka) > 0 {
		sat.Notes += "; also " + strings.Join(aka, ", ")
	}
	used := map[string]bool{}
	// Cross-band channels first, then same-band (half-duplex) ones.
	transmit := slices.Clone(c.Transmitters)
	slices.SortStableFunc(transmit, func(a, b store.CatalogTransmitter) int {
		same := func(t store.CatalogTransmitter) int {
			if Workable(t) == Simplex {
				return 1
			}
			return 0
		}
		return same(a) - same(b)
	})
	for _, t := range transmit {
		if !Transmits(Workable(t)) {
			continue
		}
		if !t.Alive || t.Status != "active" {
			continue
		}
		tp, err := ToTransponder(t)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", t.Description, err))
			continue
		}
		base := tp.Name
		for i := 2; used[strings.ToLower(tp.Name)]; i++ {
			tp.Name = cleanName(fmt.Sprintf("%s %d", base, i))
		}
		used[strings.ToLower(tp.Name)] = true
		sat.Transponders = append(sat.Transponders, tp)
	}
	// Listen-only channels go on the receiver that already covers their band
	// in the duplex setup, so switching to them needs no band swap.
	rxFor := map[uint64]string{} // band (100 MHz) -> receiver
	for _, tp := range sat.Transponders {
		if tp.SameBand() {
			continue
		}
		down := "Main"
		if tp.UplinkBand == "Main" {
			down = "Sub"
		}
		up := map[string]string{"Main": "Sub", "Sub": "Main"}[down]
		rxFor[tp.DownlinkLowHz/100_000_000] = down
		rxFor[tp.UplinkLowHz/100_000_000] = up
	}
	// Beacons first (CW, then voice), data channels last; by frequency within.
	rank := func(t store.CatalogTransmitter) int {
		switch ModeClass(t.Mode) {
		case "cw":
			return 0
		case "fm", "ssb":
			return 1
		}
		return 2
	}
	listen := slices.Clone(c.Transmitters)
	slices.SortStableFunc(listen, func(a, b store.CatalogTransmitter) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return cmp.Compare(a.DownlinkLow, b.DownlinkLow)
	})
	for i := range sat.Transponders {
		if tp := &sat.Transponders[i]; tp.SameBand() {
			if rx, ok := rxFor[tp.DownlinkLowHz/100_000_000]; ok && rx == "Sub" {
				tp.UplinkBand = "Main" // the receiver on Sub works it
			}
		}
	}
	// A listen-only channel on a frequency and mode already covered (the
	// ISS lists 145.800 FM for crew R1, crew R2+3 and SSTV) adds nothing.
	heard := map[string]bool{}
	for _, tp := range sat.Transponders {
		heard[fmt.Sprintf("%d/%s", tp.DownlinkLowHz, tp.DownlinkMode)] = true
	}
	for _, t := range listen {
		if Workable(t) != RXOnly || !t.Alive || t.Status != "active" {
			continue
		}
		tp, err := ToBeacon(t)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", t.Description, err))
			continue
		}
		key := fmt.Sprintf("%d/%s", tp.DownlinkLowHz, tp.DownlinkMode)
		if heard[key] {
			continue
		}
		heard[key] = true
		if rx, ok := rxFor[tp.DownlinkLowHz/100_000_000]; ok && rx == "Sub" {
			tp.UplinkBand = "Main" // downlink on Sub
		}
		base := tp.Name
		for i := 2; used[strings.ToLower(tp.Name)]; i++ {
			tp.Name = cleanName(fmt.Sprintf("%s %d", base, i))
		}
		used[strings.ToLower(tp.Name)] = true
		sat.Transponders = append(sat.Transponders, tp)
	}
	if len(sat.Transponders) == 0 {
		sat.Status = "inactive"
	}
	return sat, skipped
}
