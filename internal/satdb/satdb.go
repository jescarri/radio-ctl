// Package satdb keeps radio-ctl's picture of the amateur satellite world up
// to date: the SatNOGS DB catalog (satellites and every transmitter,
// transponder and transceiver with its frequencies and modes) and CelesTrak
// orbital elements. Both are mirrored into the store, so prediction and
// tracking keep working offline, and refreshed in the background.
//
// Data sources:
//   - SatNOGS DB, https://db.satnogs.org (CC BY-SA 4.0): /api/satellites/,
//     /api/transmitters/
//   - CelesTrak GP, https://celestrak.org: gp.php?GROUP=amateur&FORMAT=tle,
//     plus gp.php?CATNR=n for tracked satellites outside that group.
package satdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// Sync kinds, as recorded in the store's sync status.
const (
	KindCatalog = "satnogs"
	KindTLE     = "celestrak"
)

// Refresh intervals for the background sync.
const (
	CatalogMaxAge = 7 * 24 * time.Hour
	TLEMaxAge     = 12 * time.Hour
)

// ErrOffline is returned by syncs when network access is disabled.
var ErrOffline = errors.New("satdb: network sync is disabled (--sat-sync=false)")

// ErrNoTLE is returned when a satellite has no orbital elements.
var ErrNoTLE = errors.New("satdb: no orbital elements for this satellite (sync, or paste a TLE)")

// Config configures the external sources.
type Config struct {
	SatnogsURL   string // default https://db.satnogs.org
	CelestrakURL string // default https://celestrak.org
	UserAgent    string
	Client       *http.Client
	// Offline disables all network access (syncs return ErrOffline).
	Offline bool
}

// Service is the catalog and element-set cache.
type Service struct {
	st  *store.Store
	cfg Config
	log *slog.Logger

	onChange func(what string)

	syncMu sync.Mutex // one sync at a time

	mu      sync.RWMutex
	catalog []store.CatalogSatellite
	orbits  map[int]*orbit.Sat
	tles    map[int]store.TLE
	running map[string]bool
}

// New loads the mirrored catalog and element sets from st.
func New(st *store.Store, cfg Config, log *slog.Logger) (*Service, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if cfg.SatnogsURL == "" {
		cfg.SatnogsURL = "https://db.satnogs.org"
	}
	if cfg.CelestrakURL == "" {
		cfg.CelestrakURL = "https://celestrak.org"
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "radio-ctl (amateur radio satellite tracking)"
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 90 * time.Second}
	}
	s := &Service{st: st, cfg: cfg, log: log, running: map[string]bool{}}
	if err := s.reloadCatalog(); err != nil {
		return nil, err
	}
	if err := s.reloadTLEs(); err != nil {
		return nil, err
	}
	s.adoptAndRefresh()
	return s, nil
}

// adoptAndRefresh runs at start-up, offline, against the stored catalog:
// starter satellites nobody edited become SatNOGS-sourced, and every
// SatNOGS-sourced satellite is re-derived, so improvements to the import
// (new channel kinds, tone parsing) reach existing databases without waiting
// for the weekly catalog download.
func (s *Service) adoptAndRefresh() {
	s.mu.RLock()
	empty := len(s.catalog) == 0
	s.mu.RUnlock()
	if empty {
		return
	}
	if mine, err := s.st.Satellites(); err == nil {
		for _, m := range mine {
			if m.Source == store.SourceManual && store.IsUnchangedSeed(m) {
				if err := s.st.SetSource(m.ID, store.SourceSatnogs); err == nil {
					s.log.Info("satdb: starter satellite now follows SatNOGS", "name", m.Name)
				}
			}
		}
	}
	if names := s.refreshMine(); len(names) > 0 {
		s.log.Info("satdb: satellites refreshed from the stored SatNOGS catalog", "satellites", names)
	}
}

// OnChange registers fn, called with "catalog", "tles" or "satellites" after
// the data changed (for pushing updates to clients).
func (s *Service) OnChange(fn func(what string)) { s.onChange = fn }

func (s *Service) changed(what string) {
	if s.onChange != nil {
		s.onChange(what)
	}
}

func (s *Service) reloadCatalog() error {
	cat, err := s.st.Catalog()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.catalog = cat
	s.mu.Unlock()
	return nil
}

func (s *Service) reloadTLEs() error {
	tles, err := s.st.TLEs()
	if err != nil {
		return err
	}
	orbits := map[int]*orbit.Sat{}
	byNorad := map[int]store.TLE{}
	for _, t := range tles {
		byNorad[t.NoradID] = t
		o, err := orbit.Parse(t.Name, t.Line1, t.Line2)
		if err != nil {
			continue // deep space or corrupt: no prediction
		}
		orbits[t.NoradID] = o
	}
	s.mu.Lock()
	s.orbits, s.tles = orbits, byNorad
	s.mu.Unlock()
	return nil
}

// Orbit returns the propagator for a satellite.
func (s *Service) Orbit(norad int) (*orbit.Sat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if o, ok := s.orbits[norad]; ok {
		return o, nil
	}
	if _, ok := s.tles[norad]; ok {
		return nil, orbit.ErrDeepSpace
	}
	return nil, ErrNoTLE
}

// TLE returns the stored element set of a satellite.
func (s *Service) TLE(norad int) (store.TLE, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tles[norad]
	return t, ok
}

// SetTLE stores an element set entered by hand (2 or 3 lines).
func (s *Service) SetTLE(text string) (store.TLE, error) {
	o, err := orbit.ParseText(text)
	if err != nil && !errors.Is(err, orbit.ErrDeepSpace) {
		return store.TLE{}, &store.ValidationError{Msg: err.Error()}
	}
	if o == nil {
		return store.TLE{}, &store.ValidationError{Msg: "deep-space orbits (period ≥ 225 min) cannot be tracked"}
	}
	t := store.TLE{NoradID: o.NoradID, Name: o.Name, Line1: o.Line1, Line2: o.Line2, Epoch: o.Epoch,
		Source: "manual", FetchedAt: time.Now().UTC()}
	if _, err := s.st.PutTLEs([]store.TLE{t}); err != nil {
		return t, err
	}
	if err := s.reloadTLEs(); err != nil {
		return t, err
	}
	s.changed("tles")
	return t, nil
}

// DeleteTLE removes a stored element set.
func (s *Service) DeleteTLE(norad int) error {
	if err := s.st.DeleteTLE(norad); err != nil {
		return err
	}
	if err := s.reloadTLEs(); err != nil {
		return err
	}
	s.changed("tles")
	return nil
}

// --- status -------------------------------------------------------------------

// Status summarises the mirrors.
type Status struct {
	Offline      bool              `json:"offline"`
	Catalog      store.SyncStatus  `json:"catalog"`
	TLE          store.SyncStatus  `json:"tle"`
	Satellites   int               `json:"satellites"`
	Transmitters int               `json:"transmitters"`
	TLEs         int               `json:"tles"`
	Running      []string          `json:"running,omitempty"`
	Sources      map[string]string `json:"sources"`
}

// Status reports what is mirrored and when it was last refreshed.
func (s *Service) Status() Status {
	st := Status{Offline: s.cfg.Offline, Sources: map[string]string{
		"catalog": s.cfg.SatnogsURL + " (SatNOGS DB, CC BY-SA 4.0)",
		"tle":     s.cfg.CelestrakURL + " (CelesTrak GP)",
	}}
	if all, err := s.st.SyncStatuses(); err == nil {
		st.Catalog, st.TLE = all[KindCatalog], all[KindTLE]
	}
	st.Catalog.What, st.TLE.What = KindCatalog, KindTLE
	s.mu.RLock()
	defer s.mu.RUnlock()
	st.Satellites = len(s.catalog)
	for _, c := range s.catalog {
		st.Transmitters += len(c.Transmitters)
	}
	st.TLEs = len(s.tles)
	for k := range s.running {
		st.Running = append(st.Running, k)
	}
	sort.Strings(st.Running)
	return st
}

// --- sync ---------------------------------------------------------------------

// SyncResult reports one sync.
type SyncResult struct {
	What       string   `json:"what"`
	Count      int      `json:"count"`
	Updated    int      `json:"updated,omitempty"`    // TLEs changed / my satellites refreshed
	Satellites []string `json:"satellites,omitempty"` // my satellites refreshed from SatNOGS
	Duration   float64  `json:"duration_s"`
}

func (s *Service) begin(kind string) func() {
	s.mu.Lock()
	s.running[kind] = true
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.running, kind)
		s.mu.Unlock()
	}
}

func (s *Service) record(kind string, start time.Time, count int, err error) {
	st := store.SyncStatus{What: kind, Attempted: start, OK: err == nil, Count: count}
	if err == nil {
		st.SyncedAt = start
		st.Message = fmt.Sprintf("%d in %.1fs", count, time.Since(start).Seconds())
	} else {
		st.Message = err.Error()
	}
	if perr := s.st.PutSyncStatus(st); perr != nil {
		s.log.Warn("satdb: recording sync status", "err", perr)
	}
}

func (s *Service) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.cfg.UserAgent)
	req.Header.Set("Accept", "application/json, text/plain")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return b, nil
}

// SatNOGS wire formats (fields radio-ctl uses).
type snSatellite struct {
	SatID     string `json:"sat_id"`
	Norad     *int   `json:"norad_cat_id"`
	Name      string `json:"name"`
	Names     string `json:"names"`
	Status    string `json:"status"`
	Operator  string `json:"operator"`
	Countries string `json:"countries"`
	Website   string `json:"website"`
	Launched  string `json:"launched"`
	Updated   string `json:"updated"`
}

type snTransmitter struct {
	UUID          string   `json:"uuid"`
	Description   string   `json:"description"`
	Alive         bool     `json:"alive"`
	Type          string   `json:"type"`
	UplinkLow     *float64 `json:"uplink_low"`
	UplinkHigh    *float64 `json:"uplink_high"`
	DownlinkLow   *float64 `json:"downlink_low"`
	DownlinkHigh  *float64 `json:"downlink_high"`
	DownlinkDrift *float64 `json:"downlink_drift"`
	Mode          *string  `json:"mode"`
	UplinkMode    *string  `json:"uplink_mode"`
	Invert        bool     `json:"invert"`
	Baud          *float64 `json:"baud"`
	Norad         *int     `json:"norad_cat_id"`
	Status        string   `json:"status"`
	Updated       string   `json:"updated"`
	Service       string   `json:"service"`
}

func hz(f *float64) uint64 {
	if f == nil || *f <= 0 {
		return 0
	}
	return uint64(*f)
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// buildCatalog joins SatNOGS satellites and transmitters. Satellites without
// a NORAD number, re-entered ones and ones without transmitters are dropped.
func buildCatalog(sats []snSatellite, txs []snTransmitter) []store.CatalogSatellite {
	byNorad := map[int][]store.CatalogTransmitter{}
	for _, t := range txs {
		if t.Norad == nil || *t.Norad <= 0 || t.UUID == "" {
			continue
		}
		ct := store.CatalogTransmitter{
			UUID: t.UUID, NoradID: *t.Norad, Description: strings.TrimSpace(t.Description), Type: t.Type,
			Alive: t.Alive, Status: t.Status, UplinkLow: hz(t.UplinkLow), UplinkHigh: hz(t.UplinkHigh),
			DownlinkLow: hz(t.DownlinkLow), DownlinkHigh: hz(t.DownlinkHigh), Mode: str(t.Mode),
			UplinkMode: str(t.UplinkMode), Invert: t.Invert, Service: t.Service, Updated: t.Updated,
		}
		if t.DownlinkDrift != nil {
			ct.DownlinkDrift = int64(*t.DownlinkDrift)
		}
		if t.Baud != nil {
			ct.Baud = *t.Baud
		}
		byNorad[ct.NoradID] = append(byNorad[ct.NoradID], ct)
	}
	seen := map[int]bool{}
	var out []store.CatalogSatellite
	for _, x := range sats {
		if x.Norad == nil || *x.Norad <= 0 || seen[*x.Norad] || x.Status == "re-entered" {
			continue
		}
		txs := byNorad[*x.Norad]
		if len(txs) == 0 {
			continue
		}
		seen[*x.Norad] = true
		op := x.Operator
		if op == "None" {
			op = ""
		}
		out = append(out, store.CatalogSatellite{
			NoradID: *x.Norad, SatID: x.SatID, Name: strings.TrimSpace(x.Name),
			Names:  strings.TrimSpace(spacesRe.ReplaceAllString(strings.ReplaceAll(x.Names, "\r", ", "), " ")),
			Status: x.Status, Operator: op, Countries: x.Countries, Website: x.Website, Launched: x.Launched,
			Updated: x.Updated, Transmitters: txs,
		})
	}
	return out
}

// SyncCatalog refreshes the SatNOGS mirror, then brings "my satellites" that
// were added from SatNOGS (source "satnogs") up to date.
func (s *Service) SyncCatalog(ctx context.Context) (SyncResult, error) {
	res := SyncResult{What: KindCatalog}
	if s.cfg.Offline {
		return res, ErrOffline
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	defer s.begin(KindCatalog)()
	start := time.Now().UTC()
	cat, err := s.fetchCatalog(ctx)
	if err == nil {
		err = s.st.ReplaceCatalog(cat)
	}
	s.record(KindCatalog, start, len(cat), err)
	if err != nil {
		return res, err
	}
	if err := s.reloadCatalog(); err != nil {
		return res, err
	}
	res.Count = len(cat)
	res.Satellites = s.refreshMine()
	res.Updated = len(res.Satellites)
	res.Duration = time.Since(start).Seconds()
	s.log.Info("satdb: SatNOGS catalog synced", "satellites", res.Count, "refreshed", res.Updated)
	s.changed("catalog")
	if res.Updated > 0 {
		s.changed("satellites")
	}
	return res, nil
}

func (s *Service) fetchCatalog(ctx context.Context) ([]store.CatalogSatellite, error) {
	base := strings.TrimRight(s.cfg.SatnogsURL, "/")
	b, err := s.get(ctx, base+"/api/satellites/?format=json")
	if err != nil {
		return nil, fmt.Errorf("SatNOGS satellites: %w", err)
	}
	var sats []snSatellite
	if err := json.Unmarshal(b, &sats); err != nil {
		return nil, fmt.Errorf("SatNOGS satellites: %w", err)
	}
	if b, err = s.get(ctx, base+"/api/transmitters/?format=json"); err != nil {
		return nil, fmt.Errorf("SatNOGS transmitters: %w", err)
	}
	var txs []snTransmitter
	if err := json.Unmarshal(b, &txs); err != nil {
		return nil, fmt.Errorf("SatNOGS transmitters: %w", err)
	}
	cat := buildCatalog(sats, txs)
	if len(cat) == 0 {
		return nil, errors.New("SatNOGS returned no satellites")
	}
	return cat, nil
}

// refreshMine re-derives the transponders of every satellite added from
// SatNOGS. Hand-edited satellites (source "edited" or "manual") are left
// alone. Returns the names of the satellites that changed.
func (s *Service) refreshMine() []string {
	mine, err := s.st.Satellites()
	if err != nil {
		return nil
	}
	var changed []string
	for _, m := range mine {
		if m.Source != store.SourceSatnogs || m.NoradID == 0 {
			continue
		}
		e, ok := s.entry(m.NoradID)
		if !ok {
			continue
		}
		fresh, _ := ToSatellite(e)
		if sameTransponders(m.Transponders, fresh.Transponders) {
			continue
		}
		byUUID := map[string]int64{}
		for _, t := range m.Transponders {
			byUUID[t.SatnogsUUID] = t.ID
		}
		for i := range fresh.Transponders {
			fresh.Transponders[i].ID = byUUID[fresh.Transponders[i].SatnogsUUID]
		}
		m.Transponders = fresh.Transponders
		if len(m.Transponders) == 0 {
			m.Status = "inactive"
		} else if m.Status == "inactive" {
			m.Status = "active"
		}
		if _, err := s.st.UpdateSatellite(m.ID, m); err != nil {
			s.log.Warn("satdb: refreshing satellite", "name", m.Name, "err", err)
			continue
		}
		changed = append(changed, m.Name)
	}
	return changed
}

func sameTransponders(a, b []store.Transponder) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(t store.Transponder) string {
		return fmt.Sprintf("%s|%s|%s|%d|%d|%d|%d|%s|%s|%.1f|%s", t.SatnogsUUID, t.Name, t.Type, t.UplinkLowHz, t.UplinkHighHz,
			t.DownlinkLowHz, t.DownlinkHighHz, t.UplinkMode, t.DownlinkMode, t.ToneHz, t.ToneSource)
	}
	ka := map[string]bool{}
	for _, t := range a {
		ka[key(t)] = true
	}
	for _, t := range b {
		if !ka[key(t)] {
			return false
		}
	}
	return true
}

// SyncTLEs refreshes orbital elements: CelesTrak's amateur group, plus any
// of my satellites outside it (fetched one by one, at most 50).
func (s *Service) SyncTLEs(ctx context.Context) (SyncResult, error) {
	res := SyncResult{What: KindTLE}
	if s.cfg.Offline {
		return res, ErrOffline
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	defer s.begin(KindTLE)()
	start := time.Now().UTC()
	base := strings.TrimRight(s.cfg.CelestrakURL, "/")
	b, err := s.get(ctx, base+"/NORAD/elements/gp.php?GROUP=amateur&FORMAT=tle")
	var tles []store.TLE
	if err == nil {
		tles = ParseTLEs(string(b), start)
		if len(tles) == 0 {
			err = errors.New("CelesTrak returned no element sets")
		}
	}
	if err != nil {
		err = fmt.Errorf("CelesTrak amateur group: %w", err)
		s.record(KindTLE, start, 0, err)
		return res, err
	}
	have := map[int]bool{}
	for _, t := range tles {
		have[t.NoradID] = true
	}
	var missing []int
	if mine, err := s.st.Satellites(); err == nil {
		for _, m := range mine {
			if m.NoradID > 0 && !have[m.NoradID] {
				missing = append(missing, m.NoradID)
				have[m.NoradID] = true
			}
		}
	}
	for i, n := range missing {
		if i == 50 || ctx.Err() != nil {
			break
		}
		b, err := s.get(ctx, fmt.Sprintf("%s/NORAD/elements/gp.php?CATNR=%d&FORMAT=tle", base, n))
		if err != nil {
			s.log.Warn("satdb: CelesTrak CATNR", "norad", n, "err", err)
			continue
		}
		tles = append(tles, ParseTLEs(string(b), start)...)
	}
	n, err := s.st.PutTLEs(tles)
	s.record(KindTLE, start, len(tles), err)
	if err != nil {
		return res, err
	}
	if err := s.reloadTLEs(); err != nil {
		return res, err
	}
	res.Count, res.Updated, res.Duration = len(tles), n, time.Since(start).Seconds()
	s.log.Info("satdb: element sets synced", "count", res.Count, "updated", n)
	s.changed("tles")
	return res, nil
}

// ParseTLEs reads every valid element set from TLE text (3-line format with
// names, or bare 2-line sets). Deep-space sets are kept (they are stored but
// not predicted).
func ParseTLEs(text string, fetched time.Time) []store.TLE {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if l = strings.TrimRight(l, " "); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	var out []store.TLE
	for i := 0; i+1 < len(lines); {
		name := ""
		if !strings.HasPrefix(lines[i], "1 ") && i+2 < len(lines) {
			name = strings.TrimSpace(strings.TrimPrefix(lines[i], "0 "))
			i++
		}
		l1, l2 := lines[i], lines[i+1]
		if !strings.HasPrefix(l1, "1 ") || !strings.HasPrefix(l2, "2 ") {
			i++
			continue
		}
		i += 2
		o, err := orbit.Parse(name, l1, l2)
		if err != nil && !errors.Is(err, orbit.ErrDeepSpace) {
			continue
		}
		t := store.TLE{Name: name, Line1: strings.TrimSpace(l1), Line2: strings.TrimSpace(l2), Source: "celestrak", FetchedAt: fetched}
		if o != nil {
			t.NoradID, t.Epoch = o.NoradID, o.Epoch
		} else if t.NoradID, t.Epoch = deepSpaceID(l1); t.NoradID == 0 {
			continue
		}
		out = append(out, t)
	}
	return out
}

// deepSpaceID reads the catalog number and epoch of a set orbit.Parse
// refused as deep space.
func deepSpaceID(l1 string) (int, time.Time) {
	if len(l1) < 32 {
		return 0, time.Time{}
	}
	var n int
	fmt.Sscanf(strings.TrimSpace(l1[2:7]), "%d", &n)
	var yy int
	var day float64
	fmt.Sscanf(strings.TrimSpace(l1[18:20]), "%d", &yy)
	fmt.Sscanf(strings.TrimSpace(l1[20:32]), "%g", &day)
	year := 2000 + yy
	if yy >= 57 {
		year = 1900 + yy
	}
	epoch := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration((day - 1) * 24 * float64(time.Hour)))
	return n, epoch
}

// FetchTLE fetches one satellite's elements from CelesTrak (used when a
// satellite outside the amateur group is added). A missing set is not an
// error: it returns false.
func (s *Service) FetchTLE(ctx context.Context, norad int) (bool, error) {
	if s.cfg.Offline {
		return false, ErrOffline
	}
	b, err := s.get(ctx, fmt.Sprintf("%s/NORAD/elements/gp.php?CATNR=%d&FORMAT=tle", strings.TrimRight(s.cfg.CelestrakURL, "/"), norad))
	if err != nil {
		return false, err
	}
	tles := ParseTLEs(string(b), time.Now().UTC())
	if len(tles) == 0 {
		return false, nil
	}
	if _, err := s.st.PutTLEs(tles); err != nil {
		return false, err
	}
	if err := s.reloadTLEs(); err != nil {
		return false, err
	}
	s.changed("tles")
	return true, nil
}

// Sync runs what ("all", "catalog" or "tle"). "all" syncs the catalog first
// so newly added satellites get elements too.
func (s *Service) Sync(ctx context.Context, what string) ([]SyncResult, error) {
	var out []SyncResult
	if what == "all" || what == "catalog" || what == "" {
		r, err := s.SyncCatalog(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	if what == "all" || what == "tle" || what == "" {
		r, err := s.SyncTLEs(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Run keeps the mirrors fresh until ctx ends: the catalog when older than
// CatalogMaxAge, element sets when older than TLEMaxAge. Failures are retried
// at the next check (every 30 minutes); the first check runs after delay.
func (s *Service) Run(ctx context.Context, delay time.Duration) {
	if s.cfg.Offline {
		return
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.syncStale(ctx)
		t.Reset(30 * time.Minute)
	}
}

func (s *Service) syncStale(ctx context.Context) {
	st := s.Status()
	if time.Since(st.Catalog.SyncedAt) > CatalogMaxAge && time.Since(st.Catalog.Attempted) > 25*time.Minute {
		if _, err := s.SyncCatalog(ctx); err != nil {
			s.log.Warn("satdb: catalog sync failed", "err", err)
		}
	}
	if time.Since(st.TLE.SyncedAt) > TLEMaxAge && time.Since(st.TLE.Attempted) > 25*time.Minute {
		if _, err := s.SyncTLEs(ctx); err != nil {
			s.log.Warn("satdb: element set sync failed", "err", err)
		}
	}
}
