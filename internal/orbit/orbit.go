// Package orbit predicts where amateur satellites are: look angles from a
// ground station, passes (AOS / TCA / LOS), ground tracks, visibility
// footprints and Doppler shifts. Propagation is SGP4 (github.com/akhenakh/sgp4)
// from two-line element sets; deep-space objects (orbital period ≥ 225 min,
// which need SDP4) are refused rather than predicted wrongly.
package orbit

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/akhenakh/sgp4"
)

// SpeedOfLight in km/s, the unit of range rate.
const SpeedOfLight = 299_792.458

// EarthRadiusKm is the WGS-84 equatorial radius.
const EarthRadiusKm = 6378.137

// ErrDeepSpace is returned for orbits that need the SDP4 deep-space model.
var ErrDeepSpace = errors.New("orbit: deep-space orbit (period ≥ 225 min) is not supported")

// Station is the observer (the operator's QTH).
type Station struct {
	Lat  float64 `json:"lat"`   // degrees, north positive
	Lon  float64 `json:"lon"`   // degrees, east positive
	AltM float64 `json:"alt_m"` // metres above sea level
}

// Validate checks the coordinates.
func (s Station) Validate() error {
	if math.IsNaN(s.Lat) || s.Lat < -90 || s.Lat > 90 {
		return fmt.Errorf("latitude must be between -90 and 90")
	}
	if math.IsNaN(s.Lon) || s.Lon < -180 || s.Lon > 180 {
		return fmt.Errorf("longitude must be between -180 and 180")
	}
	if math.IsNaN(s.AltM) || s.AltM < -500 || s.AltM > 9000 {
		return fmt.Errorf("altitude must be between -500 and 9000 m")
	}
	return nil
}

// Sat is a parsed element set, safe for concurrent use.
type Sat struct {
	Name    string
	NoradID int
	Line1   string
	Line2   string
	Epoch   time.Time
	tle     *sgp4.TLE
}

// Parse reads a two-line element set. name may be empty.
func Parse(name, line1, line2 string) (*Sat, error) {
	line1, line2 = strings.TrimSpace(line1), strings.TrimSpace(line2)
	tle, err := sgp4.ParseTLELines([]string{line1, line2})
	if err != nil {
		return nil, fmt.Errorf("orbit: %w", err)
	}
	if tle.MeanMotion > 0 && 1440/tle.MeanMotion >= 225 {
		return nil, ErrDeepSpace
	}
	s := &Sat{Name: strings.TrimSpace(name), NoradID: tle.SatelliteNumber, Line1: line1, Line2: line2, Epoch: tle.EpochTime(), tle: tle}
	if _, err := s.tle.FindPosition(0); err != nil {
		return nil, fmt.Errorf("orbit: %w", err)
	}
	return s, nil
}

// ParseText reads the first element set from TLE text (2 or 3 lines).
func ParseText(text string) (*Sat, error) {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	switch {
	case len(lines) >= 3 && strings.HasPrefix(lines[1], "1 ") && strings.HasPrefix(lines[2], "2 "):
		return Parse(strings.TrimPrefix(lines[0], "0 "), lines[1], lines[2])
	case len(lines) >= 2 && strings.HasPrefix(lines[0], "1 ") && strings.HasPrefix(lines[1], "2 "):
		return Parse("", lines[0], lines[1])
	}
	return nil, errors.New("orbit: expected a two-line element set (optionally preceded by a name line)")
}

// PeriodMinutes is the orbital period.
func (s *Sat) PeriodMinutes() float64 { return 1440 / s.tle.MeanMotion }

// Look is the satellite as seen from a station at one instant.
type Look struct {
	Time         time.Time `json:"time"`
	Az           float64   `json:"az"`             // degrees from true north
	El           float64   `json:"el"`             // degrees above the horizon
	RangeKm      float64   `json:"range_km"`       // slant range
	RangeRateKmS float64   `json:"range_rate_kms"` // positive = moving away
	Lat          float64   `json:"lat"`            // sub-satellite point
	Lon          float64   `json:"lon"`
	AltKm        float64   `json:"alt_km"`
}

// Look computes the satellite position and look angles at t.
func (s *Sat) Look(st Station, t time.Time) (Look, error) {
	// sgp4 v1.0.1 derives sidereal time from t's calendar fields without
	// converting to UTC, so a local time would rotate the sky by the zone
	// offset.
	t = t.UTC()
	eci, err := s.tle.FindPositionAtTime(t)
	if err != nil {
		return Look{}, err
	}
	sv := sgp4.StateVector{X: eci.Position.X, Y: eci.Position.Y, Z: eci.Position.Z,
		VX: eci.Velocity.X, VY: eci.Velocity.Y, VZ: eci.Velocity.Z}
	obs, err := sv.GetLookAngle(&sgp4.Location{Latitude: st.Lat, Longitude: st.Lon, Altitude: st.AltM}, t)
	if err != nil {
		return Look{}, err
	}
	lat, lon, alt := eci.ToGeodetic()
	return Look{Time: t, Az: obs.LookAngles.Azimuth, El: obs.LookAngles.Elevation, RangeKm: obs.LookAngles.Range,
		RangeRateKmS: rangeRate(eci, st), Lat: lat, Lon: wrapLon(lon), AltKm: alt}, nil
}

// earthRotation is the Earth's sidereal rotation rate in rad/s.
const earthRotation = 7.292115e-5

// rangeRate is d(range)/dt in km/s. sgp4 v1.0.1's TopocentricCoords.RangeRate
// is wrong (it scales the observer's velocity by the sidereal/solar day ratio
// instead of the rotation rate in rad/s), so it is computed here: the
// satellite's TEME velocity relative to the rotating observer, projected on
// the line of sight.
func rangeRate(eci sgp4.Eci, st Station) float64 {
	const f = 1 / 298.257223563
	e2 := f * (2 - f)
	lat, lon := st.Lat*math.Pi/180, st.Lon*math.Pi/180
	n := EarthRadiusKm / math.Sqrt(1-e2*math.Sin(lat)*math.Sin(lat))
	h := st.AltM / 1000
	x := (n + h) * math.Cos(lat) * math.Cos(lon)
	y := (n + h) * math.Cos(lat) * math.Sin(lon)
	z := (n*(1-e2) + h) * math.Sin(lat)
	g := eci.GreenwichSiderealTime()
	ox, oy, oz := x*math.Cos(g)-y*math.Sin(g), x*math.Sin(g)+y*math.Cos(g), z
	ovx, ovy := -earthRotation*oy, earthRotation*ox
	rx, ry, rz := eci.Position.X-ox, eci.Position.Y-oy, eci.Position.Z-oz
	vx, vy, vz := eci.Velocity.X-ovx, eci.Velocity.Y-ovy, eci.Velocity.Z
	return (rx*vx + ry*vy + rz*vz) / math.Sqrt(rx*rx+ry*ry+rz*rz)
}

func wrapLon(lon float64) float64 {
	lon = math.Mod(lon+180, 360)
	if lon < 0 {
		lon += 360
	}
	return lon - 180
}

// FootprintDeg is the angular radius (degrees of arc on the Earth's surface)
// of the area that sees a satellite at altKm above 0° elevation.
func FootprintDeg(altKm float64) float64 {
	if altKm <= 0 {
		return 0
	}
	return math.Acos(EarthRadiusKm/(EarthRadiusKm+altKm)) * 180 / math.Pi
}

// Doppler returns the frequency received on the ground from a transmitter
// on the satellite at hz (downlink).
func Doppler(hz float64, rangeRateKmS float64) float64 {
	return hz * (1 - rangeRateKmS/SpeedOfLight)
}

// UplinkFor returns the frequency to transmit on the ground so the satellite
// receives hz (uplink): the inverse of the downlink shift.
func UplinkFor(hz float64, rangeRateKmS float64) float64 {
	return hz / (1 - rangeRateKmS/SpeedOfLight)
}

// Pass is one pass over the station, horizon to horizon.
type Pass struct {
	NoradID  int       `json:"norad_id"`
	Name     string    `json:"name,omitempty"`
	AOS      time.Time `json:"aos"`
	TCA      time.Time `json:"tca"` // time of maximum elevation
	LOS      time.Time `json:"los"`
	AOSAz    float64   `json:"aos_az"`
	TCAAz    float64   `json:"tca_az"`
	LOSAz    float64   `json:"los_az"`
	MaxEl    float64   `json:"max_el"`
	Duration float64   `json:"duration_s"`
	// InProgress marks a pass already above the horizon at the search start
	// (AOS is then in the past).
	InProgress bool `json:"in_progress,omitempty"`
}

// coarseStep scans for horizon crossings; LEO passes last minutes, so 20 s
// only misses grazes too short to work.
const coarseStep = 20 * time.Second

// Passes finds passes starting between from and to with a maximum elevation
// of at least minEl degrees. A pass in progress at from is included.
func (s *Sat) Passes(st Station, from, to time.Time, minEl float64) ([]Pass, error) {
	from, to = from.UTC(), to.UTC()
	el := func(t time.Time) (float64, error) {
		l, err := s.Look(st, t)
		return l.El, err
	}
	var out []Pass
	prevT := from
	prev, err := el(prevT)
	if err != nil {
		return nil, err
	}
	var cur *Pass
	if prev > 0 {
		// Already in view: find the real AOS behind us.
		aos := from
		for back := from.Add(-coarseStep); from.Sub(back) <= 3*time.Hour; back = back.Add(-coarseStep) {
			e, err := el(back)
			if err != nil {
				return nil, err
			}
			if e <= 0 {
				if aos, err = s.crossing(st, back, back.Add(coarseStep), true); err != nil {
					return nil, err
				}
				break
			}
		}
		cur = &Pass{AOS: aos, InProgress: true}
	}
	// Keep scanning past `to` until an open pass sets.
	for t := from.Add(coarseStep); t.Before(to) || (cur != nil && t.Before(to.Add(3*time.Hour))); t = t.Add(coarseStep) {
		e, err := el(t)
		if err != nil {
			return out, err
		}
		if prev <= 0 && e > 0 && t.Before(to) {
			aos, err := s.crossing(st, prevT, t, true)
			if err != nil {
				return out, err
			}
			cur = &Pass{AOS: aos}
		}
		if prev > 0 && e <= 0 && cur != nil {
			los, err := s.crossing(st, prevT, t, false)
			if err != nil {
				return out, err
			}
			cur.LOS = los
			if err := s.finish(st, cur); err != nil {
				return out, err
			}
			if cur.MaxEl >= minEl {
				out = append(out, *cur)
			}
			cur = nil
		}
		prevT, prev = t, e
	}
	return out, nil
}

// crossing bisects the horizon crossing between a (below/above) and b to
// within 100 ms. rising: el(a) <= 0 < el(b).
func (s *Sat) crossing(st Station, a, b time.Time, rising bool) (time.Time, error) {
	for b.Sub(a) > 100*time.Millisecond {
		m := a.Add(b.Sub(a) / 2)
		l, err := s.Look(st, m)
		if err != nil {
			return m, err
		}
		if (l.El > 0) == rising {
			b = m
		} else {
			a = m
		}
	}
	if rising {
		return b.Round(time.Second), nil
	}
	return a.Round(time.Second), nil
}

// finish fills TCA (golden-section search for the elevation peak) and the
// azimuths.
func (s *Sat) finish(st Station, p *Pass) error {
	a, b := p.AOS, p.LOS
	elAt := func(t time.Time) float64 {
		l, err := s.Look(st, t)
		if err != nil {
			return math.Inf(-1)
		}
		return l.El
	}
	const g = 0.6180339887498949
	for b.Sub(a) > 500*time.Millisecond {
		d := time.Duration(float64(b.Sub(a)) * g)
		c1, c2 := b.Add(-d), a.Add(d)
		if elAt(c1) < elAt(c2) {
			a = c1
		} else {
			b = c2
		}
	}
	p.TCA = a.Add(b.Sub(a) / 2).Round(time.Second)
	for _, x := range []struct {
		t  time.Time
		az *float64
	}{{p.AOS, &p.AOSAz}, {p.TCA, &p.TCAAz}, {p.LOS, &p.LOSAz}} {
		l, err := s.Look(st, x.t)
		if err != nil {
			return err
		}
		*x.az = l.Az
		if x.t.Equal(p.TCA) {
			p.MaxEl = l.El
		}
	}
	p.Duration = p.LOS.Sub(p.AOS).Seconds()
	p.NoradID, p.Name = s.NoradID, s.Name
	return nil
}

// Track samples the satellite from `from` to `to` every step (for ground
// tracks and polar plots). At most 5000 points.
func (s *Sat) Track(st Station, from, to time.Time, step time.Duration) ([]Look, error) {
	if step <= 0 || !to.After(from) {
		return nil, errors.New("orbit: track needs from < to and a positive step")
	}
	if n := to.Sub(from) / step; n > 5000 {
		return nil, errors.New("orbit: track too long for its step (max 5000 points)")
	}
	var out []Look
	for t := from.UTC(); !t.After(to); t = t.Add(step) {
		l, err := s.Look(st, t)
		if err != nil {
			return out, err
		}
		out = append(out, l)
	}
	return out, nil
}
