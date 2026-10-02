package satdb

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// Filter selects catalog satellites. Transmitter-level criteria (Workable,
// Alive, Type, Mode, Band) must all hold for at least one transmitter.
type Filter struct {
	Q      string // name, other names, designation or NORAD number
	IC910  bool   // at least one transmitter the IC-910 can work in duplex
	RXOnly bool   // with IC910: also accept receive-only transmitters
	Alive  bool   // only alive, active transmitters count
	Status string // satellite status: "in orbit", "future" ("" = any)
	Type   string // Transmitter, Transceiver, Transponder
	Mode   string // fm, ssb, cw, data
	Band   string // 10m, 2m, 70cm, 23cm, 13cm, 3cm (uplink or downlink)
	HasTLE bool
	Mine   bool // only satellites already in my satellites
	Limit  int  // default 200, max 2000
	Offset int
}

// TxEntry is a catalog transmitter with its IC-910 workability.
type TxEntry struct {
	store.CatalogTransmitter
	IC910 string `json:"ic910,omitempty"` // duplex, rx or ""
	Match bool   `json:"match"`           // satisfies the transmitter filters
}

// Entry is a catalog satellite as listed by the API.
type Entry struct {
	store.CatalogSatellite
	Designation  string     `json:"designation,omitempty"`
	IC910        string     `json:"ic910,omitempty"` // best workability over transmitters
	HasTLE       bool       `json:"has_tle"`
	TLEEpoch     *time.Time `json:"tle_epoch,omitempty"`
	MyID         int64      `json:"my_id,omitempty"` // id in my satellites
	Transmitters []TxEntry  `json:"transmitters"`
}

func (f Filter) txMatch(t store.CatalogTransmitter) bool {
	if f.Alive && (!t.Alive || t.Status != "active") {
		return false
	}
	if f.IC910 {
		w := Workable(t)
		if !Transmits(w) && !(f.RXOnly && w == RXOnly) {
			return false
		}
	}
	if f.Type != "" && !strings.EqualFold(t.Type, f.Type) {
		return false
	}
	if f.Mode != "" && ModeClass(t.Mode) != strings.ToLower(f.Mode) {
		return false
	}
	if f.Band != "" && !strings.EqualFold(bandName(t.DownlinkLow), f.Band) && !strings.EqualFold(bandName(t.UplinkLow), f.Band) {
		return false
	}
	return true
}

func (f Filter) satMatch(c store.CatalogSatellite, mine map[int]int64, hasTLE bool) bool {
	if f.Status != "" && !strings.EqualFold(c.Status, f.Status) {
		return false
	}
	if f.HasTLE && !hasTLE {
		return false
	}
	if f.Mine && mine[c.NoradID] == 0 {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(f.Q)); q != "" {
		hay := strings.ToLower(c.Name + " " + c.Names + " " + strconv.Itoa(c.NoradID))
		norm := func(s string) string { return strings.NewReplacer("-", "", " ", "").Replace(s) }
		if !strings.Contains(hay, q) && !strings.Contains(norm(hay), norm(q)) {
			return false
		}
	}
	return true
}

func (s *Service) mineByNorad() map[int]int64 {
	out := map[int]int64{}
	if sats, err := s.st.Satellites(); err == nil {
		for _, m := range sats {
			if m.NoradID > 0 && out[m.NoradID] == 0 {
				out[m.NoradID] = m.ID
			}
		}
	}
	return out
}

// Query lists catalog satellites matching f, sorted by name; total counts
// all matches before paging.
func (s *Service) Query(f Filter) (entries []Entry, total int) {
	if f.Limit <= 0 {
		f.Limit = 200
	}
	f.Limit = min(f.Limit, 2000)
	mine := s.mineByNorad()
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries = []Entry{}
	for _, c := range s.catalog {
		t, hasTLE := s.tles[c.NoradID]
		if !f.satMatch(c, mine, hasTLE) {
			continue
		}
		any := false
		for _, tx := range c.Transmitters {
			if f.txMatch(tx) {
				any = true
				break
			}
		}
		if !any {
			continue
		}
		total++
		if total <= f.Offset || len(entries) >= f.Limit {
			continue
		}
		e := s.makeEntry(c, mine[c.NoradID], hasTLE, t)
		for i := range e.Transmitters {
			e.Transmitters[i].Match = f.txMatch(e.Transmitters[i].CatalogTransmitter)
		}
		entries = append(entries, e)
	}
	return entries, total
}

func (s *Service) makeEntry(c store.CatalogSatellite, myID int64, hasTLE bool, t store.TLE) Entry {
	e := Entry{CatalogSatellite: c, Designation: Designation(c), HasTLE: hasTLE, MyID: myID, Transmitters: []TxEntry{}}
	if hasTLE {
		ep := t.Epoch
		e.TLEEpoch = &ep
	}
	for _, tx := range c.Transmitters {
		w := Workable(tx)
		if tx.Alive && tx.Status == "active" {
			switch {
			case w == Duplex, w == Simplex && e.IC910 != Duplex, w == RXOnly && e.IC910 == "":
				e.IC910 = w
			}
		}
		e.Transmitters = append(e.Transmitters, TxEntry{CatalogTransmitter: tx, IC910: w, Match: true})
	}
	return e
}

// entry returns the raw catalog satellite (caller must not hold s.mu).
func (s *Service) entry(norad int) (store.CatalogSatellite, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.catalog {
		if c.NoradID == norad {
			return c, true
		}
	}
	return store.CatalogSatellite{}, false
}

// Entry returns one catalog satellite.
func (s *Service) Entry(norad int) (Entry, bool) {
	c, ok := s.entry(norad)
	if !ok {
		return Entry{}, false
	}
	myID := s.mineByNorad()[norad]
	t, hasTLE := s.TLE(norad)
	return s.makeEntry(c, myID, hasTLE, t), true
}

// Preview returns the satellite AddToMine would store, without storing it.
func (s *Service) Preview(norad int) (store.Satellite, []string, bool) {
	c, ok := s.entry(norad)
	if !ok {
		return store.Satellite{}, nil, false
	}
	sat, skipped := ToSatellite(c)
	return sat, skipped, true
}

// ErrExists is returned by AddToMine when the satellite is already in my
// satellites and replace was not requested.
type ErrExists struct{ Sat store.Satellite }

func (e *ErrExists) Error() string {
	return fmt.Sprintf("%s (NORAD %d) is already in your satellites", e.Sat.Name, e.Sat.NoradID)
}

// AddToMine copies a catalog satellite into my satellites (source
// "satnogs", kept up to date by later syncs). With replace, an existing
// entry for the same NORAD number is overwritten (name and favourite kept).
func (s *Service) AddToMine(norad int, replace bool) (sat store.Satellite, created bool, skipped []string, err error) {
	c, ok := s.entry(norad)
	if !ok {
		return sat, false, nil, store.ErrNotFound
	}
	fresh, skipped := ToSatellite(c)
	if len(fresh.Transponders) == 0 {
		return sat, false, skipped, &store.ValidationError{Msg: fmt.Sprintf(
			"%s has no alive transmitter the IC-910 can work or receive (2 m, 70 cm, 23 cm in FM, SSB or CW)", fresh.Name)}
	}
	existing, err := s.st.SatelliteByNorad(norad)
	switch {
	case err == nil && !replace:
		return existing, false, skipped, &ErrExists{Sat: existing}
	case err == nil:
		fresh.Name, fresh.Favorite = existing.Name, existing.Favorite
		keepHandTones(fresh.Transponders, existing.Transponders)
		sat, err = s.st.UpdateSatellite(existing.ID, fresh)
	case errors.Is(err, store.ErrNotFound):
		sat, err = s.st.CreateSatellite(fresh)
		var ve *store.ValidationError
		if errors.As(err, &ve) && strings.Contains(ve.Msg, "already exists") {
			fresh.Name = cleanName(fmt.Sprintf("%s %d", fresh.Name, norad))
			sat, err = s.st.CreateSatellite(fresh)
		}
		created = err == nil
	}
	if err == nil {
		s.changed("satellites")
	}
	return sat, created, skipped, err
}

// keepHandTones carries tones set by hand over to re-imported channels on the
// same frequencies whose tone SatNOGS does not state.
func keepHandTones(fresh, old []store.Transponder) {
	for i := range fresh {
		f := &fresh[i]
		if f.ToneSource != "" || f.ReceiveOnly() {
			continue
		}
		for _, o := range old {
			if o.ToneSource == store.ToneManual && o.ToneHz != 0 && o.UplinkLowHz == f.UplinkLowHz && o.DownlinkLowHz == f.DownlinkLowHz {
				f.ToneHz, f.ToneSource = o.ToneHz, store.ToneManual
				break
			}
		}
	}
}
