package store

import (
	"encoding/json"
	"regexp"
	"strings"
)

// CallsignKey is the settings key holding the station callsign. The TX
// arbiter refuses every transmission until it is set (ADR-0002 §3), and the
// TNC profiles use it as MYCALL (ADR-0001).
const CallsignKey = "callsign"

var callsignRE = regexp.MustCompile(`^[A-Z0-9]{1,3}[0-9][A-Z0-9]{0,4}(/[A-Z0-9]{1,4})?(-([0-9]|1[0-5]))?$`)

// NormalizeCallsign upper-cases and validates a callsign (an optional /suffix
// and AX.25 SSID -0..-15 are allowed). "" is valid and means "not set".
func NormalizeCallsign(c string) (string, error) {
	c = strings.ToUpper(strings.TrimSpace(c))
	if c == "" {
		return "", nil
	}
	if !callsignRE.MatchString(c) {
		return "", invalid("%q is not a valid callsign", c)
	}
	return c, nil
}

// Callsign returns the configured station callsign ("" when unset).
func (s *Store) Callsign() string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, CallsignKey).Scan(&v); err != nil {
		return ""
	}
	var c string
	if json.Unmarshal([]byte(v), &c) != nil {
		return ""
	}
	return c
}

// PutCallsign validates and stores the callsign ("" clears it).
func (s *Store) PutCallsign(c string) (string, error) {
	c, err := NormalizeCallsign(c)
	if err != nil {
		return "", err
	}
	var val any = c
	if c == "" {
		val = nil
	}
	_, err = s.PutSettings(map[string]any{CallsignKey: val})
	return c, err
}
