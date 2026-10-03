// Package aprs parses APRS information fields (APRS Protocol Reference 1.0.1
// plus the 1.1/1.2 updates collected in wb2osz/aprsspec) and builds the
// packets radio-ctl sends: messages, acks and position beacons.
//
// Covered: positions (uncompressed, compressed, with and without timestamp,
// ambiguity, course/speed, PHG, altitude), Mic-E, objects, items, status,
// messages / acks / rejs / reply-acks / bulletins / announcements,
// telemetry and its PARM/UNIT/EQNS/BITS metadata, positionless and
// position-embedded weather, $GPRMC/$GPGGA, and third-party (}) packets,
// which are parsed recursively. Direwolf's decode_aprs is the test oracle.
package aprs

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/ax25"
)

// Packet types.
const (
	TypePosition     = "position"
	TypeMicE         = "mic-e"
	TypeObject       = "object"
	TypeItem         = "item"
	TypeStatus       = "status"
	TypeMessage      = "message"
	TypeWeather      = "weather"
	TypeTelemetry    = "telemetry"
	TypeCapabilities = "capabilities"
	TypeNMEA         = "nmea"
	TypeOther        = "other"
)

// Position is a decoded location.
type Position struct {
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Ambiguity  int     `json:"ambiguity,omitempty"` // digits blanked (0–4)
	Compressed bool    `json:"compressed,omitempty"`
}

// Weather values in metric units; nil = not reported.
type Weather struct {
	WindDir     *int     `json:"wind_dir,omitempty"`    // degrees
	WindKmh     *float64 `json:"wind_kmh,omitempty"`    // sustained
	GustKmh     *float64 `json:"gust_kmh,omitempty"`    // peak in the last 5 minutes
	TempC       *float64 `json:"temp_c,omitempty"`      //
	RainHourMm  *float64 `json:"rain_1h_mm,omitempty"`  //
	Rain24hMm   *float64 `json:"rain_24h_mm,omitempty"` //
	RainMidMm   *float64 `json:"rain_midnight_mm,omitempty"`
	Humidity    *int     `json:"humidity,omitempty"`     // %
	PressureHPa *float64 `json:"pressure_hpa,omitempty"` // sea level
	Luminosity  *int     `json:"luminosity,omitempty"`   // W/m²
}

// Message kinds.
const (
	MsgText         = "message"
	MsgAck          = "ack"
	MsgRej          = "rej"
	MsgBulletin     = "bulletin"
	MsgAnnouncement = "announcement"
	MsgTelemetryDef = "telemetry-def" // PARM. UNIT. EQNS. BITS.
)

// Message is an APRS message (":ADDRESSEE:text{id").
type Message struct {
	Addressee string `json:"addressee"`
	Kind      string `json:"kind"`
	Text      string `json:"text,omitempty"`
	ID        string `json:"id,omitempty"`        // message number (text) or the number acked/rejected
	ReplyAck  string `json:"reply_ack,omitempty"` // "{MM}AA" reply-ack: AA acknowledges our MM
}

// Telemetry is a "T#" report.
type Telemetry struct {
	Seq     string    `json:"seq"`
	Analog  []float64 `json:"analog"`
	Digital string    `json:"digital,omitempty"`
}

// Packet is one decoded APRS packet.
type Packet struct {
	Src  string   `json:"src"`
	Dst  string   `json:"dst"`
	Path []string `json:"path,omitempty"`
	Raw  string   `json:"raw"` // TNC2 monitor format

	Type        string     `json:"type"`
	Position    *Position  `json:"position,omitempty"`
	SymbolTable string     `json:"symbol_table,omitempty"` // "/" primary, "\\" alternate, or an overlay
	SymbolCode  string     `json:"symbol_code,omitempty"`
	Timestamp   string     `json:"timestamp,omitempty"` // as sent (DDHHMMz, HHMMSSh, DDHHMM/)
	Messaging   bool       `json:"messaging,omitempty"` // the station can receive messages
	CourseDeg   *int       `json:"course,omitempty"`
	SpeedKmh    *float64   `json:"speed_kmh,omitempty"`
	AltitudeM   *float64   `json:"altitude_m,omitempty"`
	PHG         string     `json:"phg,omitempty"`
	Comment     string     `json:"comment,omitempty"`
	Status      string     `json:"status,omitempty"`
	ObjectName  string     `json:"object,omitempty"` // objects and items
	Killed      bool       `json:"killed,omitempty"`
	MicEStatus  string     `json:"mic_e_status,omitempty"`
	Weather     *Weather   `json:"weather,omitempty"`
	Message     *Message   `json:"message,omitempty"`
	Telemetry   *Telemetry `json:"telemetry,omitempty"`
	ThirdParty  *Packet    `json:"third_party,omitempty"` // the inner packet of a } packet
	Error       string     `json:"error,omitempty"`       // parse problem (the packet is still logged)
}

// Reporter is who the information is about: the object/item name, the
// third-party originator, or the source.
func (p *Packet) Reporter() string {
	if p.ThirdParty != nil {
		return p.ThirdParty.Reporter()
	}
	if p.ObjectName != "" {
		return p.ObjectName
	}
	return p.Src
}

const knotsToKmh = 1.852
const mphToKmh = 1.609344

// ParseFrame parses a UI frame.
func ParseFrame(f *ax25.Frame) *Packet {
	p := &Packet{Src: f.Src.String(), Dst: f.Dst.String(), Raw: f.String()}
	for i, d := range f.Path {
		s := d.String()
		last := true
		for _, e := range f.Path[i+1:] {
			if e.H {
				last = false
			}
		}
		if d.H && last {
			s += "*"
		}
		p.Path = append(p.Path, s)
	}
	parseInfo(p, string(f.Info), f.Dst.Call)
	return p
}

// Parse parses a TNC2 line ("SRC>DST,PATH:info").
func Parse(line string) (*Packet, error) {
	f, err := ax25.ParseTNC2(line)
	if err != nil {
		return nil, err
	}
	return ParseFrame(f), nil
}

func parseInfo(p *Packet, info, dstCall string) {
	// Many senders end the information field with CR and/or LF.
	info = strings.TrimRight(info, "\r\n")
	if info == "" {
		p.Type = TypeOther
		return
	}
	var err error
	switch info[0] {
	case '!', '=':
		p.Type = TypePosition
		p.Messaging = info[0] == '='
		err = p.parsePosition(info[1:])
	case '/', '@':
		p.Type = TypePosition
		p.Messaging = info[0] == '@'
		if len(info) < 8 {
			err = errors.New("short timestamped position")
			break
		}
		p.Timestamp = info[1:8]
		err = p.parsePosition(info[8:])
	case '`', '\'', 0x1c, 0x1d:
		p.Type = TypeMicE
		err = p.parseMicE(info, dstCall)
	case ';':
		p.Type = TypeObject
		err = p.parseObject(info)
	case ')':
		p.Type = TypeItem
		err = p.parseItem(info)
	case '>':
		p.Type = TypeStatus
		s := info[1:]
		if len(s) >= 7 && s[6] == 'z' && allDigits(s[:6]) {
			p.Timestamp, s = s[:7], s[7:]
		}
		p.Status = s
	case ':':
		p.Type = TypeMessage
		err = p.parseMessage(info)
	case '_':
		p.Type = TypeWeather
		if len(info) < 9 {
			err = errors.New("short weather report")
			break
		}
		p.Timestamp = info[1:9]
		p.Weather, p.Comment = parseWeather(info[9:], true)
	case 'T':
		if strings.HasPrefix(info, "T#") {
			p.Type = TypeTelemetry
			err = p.parseTelemetry(info[2:])
		} else {
			p.Type = TypeOther
			p.Comment = info
		}
	case '$':
		p.Type = TypeNMEA
		err = p.parseNMEA(info)
	case '<':
		p.Type = TypeCapabilities
		p.Comment = info[1:]
	case '}':
		inner, perr := parseLenient(info[1:])
		if perr != nil {
			p.Type = TypeOther
			err = fmt.Errorf("third-party: %w", perr)
			break
		}
		p.ThirdParty = inner
		p.Type = inner.Type
	default:
		// Some TNCs put "!" later in the field (up to the 40th character).
		if i := strings.IndexByte(info, '!'); i > 0 && i < 40 {
			p.Type = TypePosition
			if perr := p.parsePosition(info[i+1:]); perr == nil {
				return
			}
			p.Position = nil
		}
		p.Type = TypeOther
		p.Comment = info
	}
	if err != nil {
		p.Error = err.Error()
	}
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// --- positions ------------------------------------------------------------------------

func (p *Packet) parsePosition(s string) error {
	if len(s) == 0 {
		return errors.New("empty position")
	}
	c := s[0]
	if c == '/' || c == '\\' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'j') {
		if len(s) >= 13 {
			return p.parseCompressed(s)
		}
	}
	if len(s) < 19 {
		return errors.New("short position")
	}
	lat, amb, err := parseLat(s[0:8])
	if err != nil {
		return err
	}
	lon, err := parseLon(s[9:18], amb)
	if err != nil {
		return err
	}
	p.Position = &Position{Lat: lat, Lon: lon, Ambiguity: amb}
	p.SymbolTable, p.SymbolCode = s[8:9], s[18:19]
	rest := s[19:]
	if p.SymbolCode == "_" {
		// Weather station: "ddd/sss" is wind direction/speed.
		var w *Weather
		w, rest = parseWeather(rest, false)
		p.Weather = w
		p.Comment = rest
		return nil
	}
	rest = p.parseExtension(rest)
	p.Comment = p.parseAltitude(rest)
	return nil
}

// parseLat: "DDMM.mmN", digits may be blanked by spaces (ambiguity).
func parseLat(s string) (float64, int, error) {
	if len(s) != 8 || s[4] != '.' {
		return 0, 0, fmt.Errorf("bad latitude %q", s)
	}
	digits := []byte(s[0:4] + s[5:7])
	amb := 0
	for i := len(digits) - 1; i >= 0 && digits[i] == ' '; i-- {
		digits[i] = '0'
		amb++
	}
	if !allDigits(string(digits)) {
		return 0, 0, fmt.Errorf("bad latitude %q", s)
	}
	deg, _ := strconv.Atoi(string(digits[0:2]))
	min, _ := strconv.ParseFloat(string(digits[2:4])+"."+string(digits[4:6]), 64)
	v := float64(deg) + min/60
	if amb > 0 { // the middle of the ambiguous area
		v += ambHalf(amb)
	}
	switch s[7] {
	case 'N', 'n':
	case 'S', 's':
		v = -v
	default:
		return 0, 0, fmt.Errorf("bad latitude hemisphere %q", s)
	}
	if v < -90 || v > 90 {
		return 0, 0, fmt.Errorf("latitude out of range %q", s)
	}
	return v, amb, nil
}

func ambHalf(amb int) float64 {
	switch amb {
	case 1:
		return 0.05 / 60
	case 2:
		return 0.5 / 60
	case 3:
		return 5.0 / 60
	case 4:
		return 0.5
	}
	return 0
}

func parseLon(s string, amb int) (float64, error) {
	if len(s) != 9 || s[5] != '.' {
		return 0, fmt.Errorf("bad longitude %q", s)
	}
	digits := []byte(s[0:5] + s[6:8])
	// The latitude's ambiguity applies to the longitude too.
	for i := 0; i < amb && i < 4; i++ {
		digits[len(digits)-1-i] = '0'
	}
	for i := range digits {
		if digits[i] == ' ' {
			digits[i] = '0'
		}
	}
	if !allDigits(string(digits)) {
		return 0, fmt.Errorf("bad longitude %q", s)
	}
	deg, _ := strconv.Atoi(string(digits[0:3]))
	min, _ := strconv.ParseFloat(string(digits[3:5])+"."+string(digits[5:7]), 64)
	v := float64(deg) + min/60 + ambHalf(amb)
	switch s[8] {
	case 'E', 'e':
	case 'W', 'w':
		v = -v
	default:
		return 0, fmt.Errorf("bad longitude hemisphere %q", s)
	}
	if v < -180 || v > 180 {
		return 0, fmt.Errorf("longitude out of range %q", s)
	}
	return v, nil
}

func b91(s string) (int, bool) {
	v := 0
	for i := 0; i < len(s); i++ {
		c := int(s[i]) - 33
		if c < 0 || c > 90 {
			return 0, false
		}
		v = v*91 + c
	}
	return v, true
}

func (p *Packet) parseCompressed(s string) error {
	table := s[0]
	y, ok1 := b91(s[1:5])
	x, ok2 := b91(s[5:9])
	if !ok1 || !ok2 {
		return errors.New("bad compressed position")
	}
	p.Position = &Position{Lat: 90 - float64(y)/380926, Lon: -180 + float64(x)/190463, Compressed: true}
	if table >= 'a' && table <= 'j' { // overlay digits are sent as a–j
		table = '0' + (table - 'a')
	}
	p.SymbolTable, p.SymbolCode = string(table), s[9:10]
	c, sp, t := s[10], s[11], s[12]
	if c != ' ' {
		ct := (int(t) - 33) >> 3 & 3
		switch {
		case ct == 2: // altitude in cs
			alt := math.Pow(1.002, float64((int(c)-33)*91+int(sp)-33)) * 0.3048
			p.AltitudeM = &alt
		case c >= '!' && c <= 'z':
			crs := (int(c) - 33) * 4
			spd := (math.Pow(1.08, float64(int(sp)-33)) - 1) * knotsToKmh
			p.CourseDeg, p.SpeedKmh = &crs, &spd
		case c == '{':
			p.PHG = fmt.Sprintf("range %.0f mi", 2*math.Pow(1.08, float64(int(sp)-33)))
		}
	}
	rest := s[13:]
	if p.SymbolCode == "_" {
		w, r := parseWeather(rest, true)
		p.Weather, p.Comment = w, r
		return nil
	}
	p.Comment = p.parseAltitude(rest)
	return nil
}

// parseExtension consumes a 7-byte data extension: CSE/SPD, PHGphgd,
// RNGrrrr, DFSshgd (APRS 1.0.1 ch. 7).
func (p *Packet) parseExtension(s string) string {
	if len(s) < 7 {
		return s
	}
	e := s[:7]
	switch {
	case e[3] == '/' && digitsOrDots(e[:3]) && digitsOrDots(e[4:7]):
		if allDigits(e[:3]) && allDigits(e[4:7]) {
			crs, _ := strconv.Atoi(e[:3])
			spd, _ := strconv.Atoi(e[4:7])
			kmh := float64(spd) * knotsToKmh
			if crs != 0 || spd != 0 {
				if crs == 360 {
					crs = 0
				}
				p.CourseDeg, p.SpeedKmh = &crs, &kmh
			}
		}
		rest := s[7:]
		// "/BRG/NRQ" DF bearing follows a course/speed; keep it in the comment.
		return rest
	case strings.HasPrefix(e, "PHG") && allDigits(e[3:6]):
		p.PHG = e
		return s[7:]
	case strings.HasPrefix(e, "RNG") && allDigits(e[3:7]):
		p.PHG = e
		return s[7:]
	case strings.HasPrefix(e, "DFS") && allDigits(e[3:7]):
		p.PHG = e
		return s[7:]
	}
	return s
}

func digitsOrDots(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && s[i] != '.' && s[i] != ' ' {
			return false
		}
	}
	return true
}

// parseAltitude extracts "/A=nnnnnn" (feet, may be negative) from a comment.
func (p *Packet) parseAltitude(c string) string {
	i := strings.Index(c, "/A=")
	if i < 0 || len(c) < i+9 {
		return c
	}
	v, err := strconv.Atoi(c[i+3 : i+9])
	if err != nil {
		return c
	}
	m := float64(v) * 0.3048
	p.AltitudeM = &m
	return c[:i] + c[i+9:]
}

// --- Mic-E -----------------------------------------------------------------------------

var micEStd = [8]string{"Emergency", "Priority", "Special", "Committed", "Returning", "In Service", "En Route", "Off Duty"}

func (p *Packet) parseMicE(info, dst string) error {
	if len(dst) != 6 {
		return errors.New("Mic-E destination must be 6 characters")
	}
	if len(info) < 9 {
		return errors.New("short Mic-E packet")
	}
	var digits [6]byte
	var bits [3]int // 0 = 0, 1 = standard 1, 2 = custom 1
	amb := 0
	for i := 0; i < 6; i++ {
		c := dst[i]
		switch {
		case c >= '0' && c <= '9':
			digits[i] = c
		case c >= 'A' && c <= 'J':
			digits[i] = c - 'A' + '0'
			if i < 3 {
				bits[i] = 2
			}
		case c >= 'P' && c <= 'Y':
			digits[i] = c - 'P' + '0'
			if i < 3 {
				bits[i] = 1
			}
		case c == 'K':
			digits[i] = '0'
			amb++
			if i < 3 {
				bits[i] = 2
			}
		case c == 'L':
			digits[i] = '0'
			amb++
		case c == 'Z':
			digits[i] = '0'
			amb++
			if i < 3 {
				bits[i] = 1
			}
		default:
			return fmt.Errorf("bad Mic-E destination %q", dst)
		}
	}
	north := dst[3] >= 'P'
	lonOff := dst[4] >= 'P'
	west := dst[5] >= 'P'

	deg, _ := strconv.Atoi(string(digits[0:2]))
	min, _ := strconv.ParseFloat(string(digits[2:4])+"."+string(digits[4:6]), 64)
	lat := float64(deg) + min/60 + ambHalf(amb)
	if !north {
		lat = -lat
	}

	d := int(info[1]) - 28
	if lonOff {
		d += 100
	}
	if d >= 180 && d <= 189 {
		d -= 80
	} else if d >= 190 && d <= 199 {
		d -= 190
	}
	m := int(info[2]) - 28
	if m >= 60 {
		m -= 60
	}
	h := int(info[3]) - 28
	lon := float64(d) + (float64(m)+float64(h)/100)/60
	if west {
		lon = -lon
	}
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 || m < 0 || h < 0 || h > 99 {
		return errors.New("Mic-E position out of range")
	}
	p.Position = &Position{Lat: lat, Lon: lon, Ambiguity: amb}

	sp := int(info[4]) - 28
	dc := int(info[5]) - 28
	se := int(info[6]) - 28
	spd := sp*10 + dc/10
	if spd >= 800 {
		spd -= 800
	}
	crs := (dc%10)*100 + se
	if crs >= 400 {
		crs -= 400
	}
	if spd > 0 || crs > 0 {
		kmh := float64(spd) * knotsToKmh
		p.SpeedKmh, p.CourseDeg = &kmh, &crs
	}
	p.SymbolCode, p.SymbolTable = info[7:8], info[8:9]

	custom := bits[0] == 2 || bits[1] == 2 || bits[2] == 2
	idx := 0
	for i := 0; i < 3; i++ {
		idx <<= 1
		if bits[i] != 0 {
			idx |= 1
		}
	}
	if custom {
		p.MicEStatus = fmt.Sprintf("Custom-%d", 7-idx)
	} else {
		p.MicEStatus = micEStd[idx]
	}

	rest := info[9:]
	// Optional telemetry/manufacturer prefix, then altitude "xxx}".
	if len(rest) > 0 && (rest[0] == '`' || rest[0] == '\'' || rest[0] == '>' || rest[0] == ']') {
		rest = rest[1:]
	}
	if len(rest) >= 4 && rest[3] == '}' {
		if v, ok := b91(rest[:3]); ok {
			alt := float64(v - 10000)
			p.AltitudeM = &alt
			rest = rest[4:]
		}
	}
	p.Comment = strings.TrimRight(rest, " ")
	return nil
}

// --- objects, items, status, messages ------------------------------------------------------

func (p *Packet) parseObject(info string) error {
	if len(info) < 18 {
		return errors.New("short object")
	}
	p.ObjectName = strings.TrimRight(info[1:10], " ")
	switch info[10] {
	case '*':
	case '_':
		p.Killed = true
	default:
		return errors.New("bad object live/killed flag")
	}
	p.Timestamp = info[11:18]
	return p.parsePosition(info[18:])
}

func (p *Packet) parseItem(info string) error {
	end := strings.IndexAny(info[1:], "!_")
	if end < 2 || end > 9 {
		return errors.New("bad item name")
	}
	p.ObjectName = info[1 : 1+end]
	p.Killed = info[1+end] == '_'
	return p.parsePosition(info[2+end:])
}

func (p *Packet) parseMessage(info string) error {
	if len(info) < 11 || info[10] != ':' {
		return errors.New("bad message addressee")
	}
	m := &Message{Addressee: strings.TrimRight(info[1:10], " "), Kind: MsgText}
	p.Message = m
	text := info[11:]
	switch {
	case strings.HasPrefix(text, "ack") && len(text) <= 8 && !strings.Contains(text, " "):
		m.Kind, m.ID = MsgAck, strings.TrimSpace(text[3:])
		return nil
	case strings.HasPrefix(text, "rej") && len(text) <= 8 && !strings.Contains(text, " "):
		m.Kind, m.ID = MsgRej, strings.TrimSpace(text[3:])
		return nil
	}
	if i := strings.LastIndexByte(text, '{'); i >= 0 && len(text)-i <= 12 {
		id := text[i+1:]
		text = text[:i]
		// Reply-ack: "{MM}AA" — MM is this message's id, AA acks ours.
		if mm, aa, ok := strings.Cut(id, "}"); ok {
			id, m.ReplyAck = mm, aa
		}
		m.ID = id
	}
	m.Text = text
	switch {
	case strings.HasPrefix(m.Addressee, "BLN") && len(m.Addressee) >= 4:
		if c := m.Addressee[3]; c >= '0' && c <= '9' {
			m.Kind = MsgBulletin
		} else {
			m.Kind = MsgAnnouncement
		}
	case strings.HasPrefix(text, "PARM.") || strings.HasPrefix(text, "UNIT.") ||
		strings.HasPrefix(text, "EQNS.") || strings.HasPrefix(text, "BITS."):
		m.Kind = MsgTelemetryDef
	}
	return nil
}

func (p *Packet) parseTelemetry(s string) error {
	parts := strings.Split(s, ",")
	if len(parts) < 2 {
		return errors.New("bad telemetry")
	}
	t := &Telemetry{Seq: parts[0]}
	for i, v := range parts[1:] {
		if i == 5 {
			t.Digital = strings.TrimSpace(v)
			if len(t.Digital) > 8 {
				t.Digital = t.Digital[:8]
			}
			break
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return fmt.Errorf("bad telemetry value %q", v)
		}
		t.Analog = append(t.Analog, f)
	}
	p.Telemetry = t
	return nil
}

// --- weather ---------------------------------------------------------------------------------

// parseWeather reads weather fields. positionless reports start with
// "cDDDsSSS"; position reports with "DDD/SSS".
func parseWeather(s string, positionless bool) (*Weather, string) {
	w := &Weather{}
	num := func(field string) (float64, bool) {
		f := strings.TrimSpace(field)
		if f == "" || strings.Trim(f, ".") == "" {
			return 0, false
		}
		v, err := strconv.ParseFloat(f, 64)
		return v, err == nil
	}
	if !positionless && len(s) >= 7 && s[3] == '/' {
		if v, ok := num(s[:3]); ok {
			d := int(v)
			w.WindDir = &d
		}
		if v, ok := num(s[4:7]); ok {
			k := v * mphToKmh
			w.WindKmh = &k
		}
		s = s[7:]
	}
	widths := map[byte]int{'c': 3, 's': 3, 'g': 3, 't': 3, 'r': 3, 'p': 3, 'P': 3, 'h': 2, 'b': 5, 'L': 3, 'l': 3}
	for len(s) > 0 {
		n, ok := widths[s[0]]
		if !ok || len(s) < 1+n {
			break
		}
		field := s[1 : 1+n]
		key := s[0]
		s = s[1+n:]
		v, ok := num(field)
		if !ok {
			continue
		}
		switch key {
		case 'c':
			d := int(v)
			w.WindDir = &d
		case 's':
			k := v * mphToKmh
			w.WindKmh = &k
		case 'g':
			k := v * mphToKmh
			w.GustKmh = &k
		case 't':
			c := (v - 32) * 5 / 9
			w.TempC = &c
		case 'r':
			mm := v * 0.254
			w.RainHourMm = &mm
		case 'p':
			mm := v * 0.254
			w.Rain24hMm = &mm
		case 'P':
			mm := v * 0.254
			w.RainMidMm = &mm
		case 'h':
			h := int(v)
			if h == 0 {
				h = 100
			}
			w.Humidity = &h
		case 'b':
			hp := v / 10
			w.PressureHPa = &hp
		case 'L':
			l := int(v)
			w.Luminosity = &l
		case 'l':
			l := int(v) + 1000
			w.Luminosity = &l
		}
	}
	return w, s
}

// --- NMEA ------------------------------------------------------------------------------------

func (p *Packet) parseNMEA(s string) error {
	if i := strings.IndexByte(s, '*'); i > 0 {
		s = s[:i]
	}
	f := strings.Split(s, ",")
	var lat, ns, lon, ew string
	switch {
	case strings.HasSuffix(f[0], "RMC") && len(f) >= 9:
		if f[2] != "A" {
			return errors.New("NMEA RMC without a fix")
		}
		lat, ns, lon, ew = f[3], f[4], f[5], f[6]
		if v, err := strconv.ParseFloat(f[7], 64); err == nil {
			k := v * knotsToKmh
			p.SpeedKmh = &k
		}
		if v, err := strconv.ParseFloat(f[8], 64); err == nil {
			c := int(v)
			p.CourseDeg = &c
		}
	case strings.HasSuffix(f[0], "GGA") && len(f) >= 10:
		lat, ns, lon, ew = f[2], f[3], f[4], f[5]
		if v, err := strconv.ParseFloat(f[9], 64); err == nil {
			p.AltitudeM = &v
		}
	default:
		return errors.New("unsupported NMEA sentence")
	}
	la, err1 := nmeaCoord(lat, 2)
	lo, err2 := nmeaCoord(lon, 3)
	if err1 != nil || err2 != nil {
		return errors.New("bad NMEA coordinates")
	}
	if ns == "S" {
		la = -la
	}
	if ew == "W" {
		lo = -lo
	}
	p.Position = &Position{Lat: la, Lon: lo}
	p.SymbolTable, p.SymbolCode = "/", "/"
	return nil
}

func nmeaCoord(s string, degDigits int) (float64, error) {
	if len(s) < degDigits+2 {
		return 0, errors.New("short")
	}
	d, err := strconv.Atoi(s[:degDigits])
	if err != nil {
		return 0, err
	}
	m, err := strconv.ParseFloat(s[degDigits:], 64)
	if err != nil {
		return 0, err
	}
	return float64(d) + m/60, nil
}

// parseLenient parses a third-party header, whose calls may be APRS-IS
// names that are not valid AX.25 addresses (e.g. T2CANADA, qAR).
func parseLenient(line string) (*Packet, error) {
	head, info, ok := strings.Cut(line, ":")
	if !ok {
		return nil, errors.New("missing ':'")
	}
	src, rest, ok := strings.Cut(head, ">")
	if !ok || src == "" || rest == "" {
		return nil, errors.New("missing '>'")
	}
	parts := strings.Split(rest, ",")
	p := &Packet{Src: src, Dst: parts[0], Path: parts[1:], Raw: line}
	dst, _, _ := strings.Cut(parts[0], "-")
	parseInfo(p, info, dst)
	return p, nil
}
