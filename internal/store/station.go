package store

import (
	"encoding/json"
	"errors"
	"math"
	"strings"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
)

// StationKey is the settings key holding the ground station.
const StationKey = "station"

// ErrNoStation is returned when no ground station has been configured.
var ErrNoStation = errors.New("store: no station location configured (set it on the Tracking page or PUT /api/v1/station)")

// Station is the operator's location (QTH) for pass prediction and Doppler.
type Station struct {
	Name  string  `json:"name,omitempty"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	AltM  float64 `json:"alt_m"`
	Grid  string  `json:"grid,omitempty"`   // Maidenhead locator, derived from lat/lon
	MinEl float64 `json:"min_el"`           // passes below this peak elevation are hidden
	From  string  `json:"source,omitempty"` // how it was set: manual, grid, browser, map
}

// Normalize validates the station. When only a grid locator is given the
// position is its centre; otherwise the grid is derived from lat/lon.
func (s *Station) Normalize() error {
	s.Name = strings.TrimSpace(s.Name)
	if len(s.Name) > 64 {
		return invalid("station name is too long")
	}
	if s.Grid != "" && s.Lat == 0 && s.Lon == 0 {
		lat, lon, err := orbit.ParseGrid(s.Grid)
		if err != nil {
			return invalid("%s", err)
		}
		s.Lat, s.Lon = lat, lon
	}
	if err := (orbit.Station{Lat: s.Lat, Lon: s.Lon, AltM: s.AltM}).Validate(); err != nil {
		return invalid("%s", err)
	}
	if math.IsNaN(s.MinEl) || s.MinEl < 0 || s.MinEl > 80 {
		return invalid("min_el must be between 0 and 80 degrees")
	}
	s.Grid = orbit.Grid(s.Lat, s.Lon)
	switch s.From {
	case "", "manual", "grid", "browser", "map":
	default:
		return invalid("source must be manual, grid, browser or map")
	}
	return nil
}

// Orbit returns the station for the orbit package.
func (s Station) Orbit() orbit.Station { return orbit.Station{Lat: s.Lat, Lon: s.Lon, AltM: s.AltM} }

// Station returns the configured station, or ErrNoStation.
func (s *Store) Station() (Station, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, StationKey).Scan(&v)
	if err != nil {
		return Station{}, ErrNoStation
	}
	var st Station
	if err := json.Unmarshal([]byte(v), &st); err != nil {
		return Station{}, ErrNoStation
	}
	return st, nil
}

// PutStation validates and stores the station.
func (s *Store) PutStation(st Station) (Station, error) {
	if err := st.Normalize(); err != nil {
		return st, err
	}
	b, _ := json.Marshal(st)
	var m any
	_ = json.Unmarshal(b, &m)
	_, err := s.PutSettings(map[string]any{StationKey: m})
	return st, err
}
