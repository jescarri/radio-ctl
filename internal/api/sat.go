package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/satdb"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/tracker"
)

// Satellite tracking endpoints: the ground station, the SatNOGS catalog and
// its sync, orbital elements, pass prediction, live positions, ground tracks
// and the Doppler tracker.

func (s *Server) satRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/station", s.getStation)
	m.HandleFunc("PUT /api/v1/station", s.putStation)

	m.HandleFunc("GET /api/v1/catalog", s.listCatalog)
	m.HandleFunc("GET /api/v1/catalog/status", s.catalogStatus)
	m.HandleFunc("POST /api/v1/catalog/sync", s.syncCatalog)
	m.HandleFunc("GET /api/v1/catalog/{norad}", s.getCatalogEntry)
	m.HandleFunc("POST /api/v1/catalog/{norad}/add", s.addFromCatalog)
	m.HandleFunc("GET /api/v1/catalog/{norad}/channels", s.catalogChannels)

	m.HandleFunc("GET /api/v1/tle/{norad}", s.getTLE)
	m.HandleFunc("PUT /api/v1/tle", s.putTLE)
	m.HandleFunc("DELETE /api/v1/tle/{norad}", s.deleteTLE)

	m.HandleFunc("PUT /api/v1/satellites/{id}/favorite", s.putFavorite)
	m.HandleFunc("GET /api/v1/passes", s.getPasses)
	m.HandleFunc("GET /api/v1/positions", s.getPositions)
	m.HandleFunc("GET /api/v1/orbit/{norad}", s.getOrbit)
	m.HandleFunc("GET /api/v1/orbit/{norad}/track", s.getTrack)

	m.HandleFunc("GET /api/v1/tracking", s.getTracking)
	m.HandleFunc("POST /api/v1/tracking", s.startTracking)
	m.HandleFunc("PUT /api/v1/tracking", s.tuneTracking)
	m.HandleFunc("POST /api/v1/tracking/resume", s.resumeTracking)
	m.HandleFunc("POST /api/v1/tracking/sync", s.syncTracking)
	m.HandleFunc("DELETE /api/v1/tracking", s.stopTracking)
}

// satErr maps satellite-side errors to HTTP.
func satErr(w http.ResponseWriter, err error) {
	var ex *satdb.ErrExists
	switch {
	case errors.Is(err, store.ErrNoStation):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "ENOSTATION"})
	case errors.Is(err, satdb.ErrNoTLE):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "ENOTLE"})
	case errors.Is(err, orbit.ErrDeepSpace):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "EDEEPSPACE"})
	case errors.Is(err, tracker.ErrNoNorad):
		badRequest(w, err.Error())
	case errors.Is(err, tracker.ErrActive):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "ENOTRACK"})
	case errors.Is(err, satdb.ErrOffline):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "EOFFLINE"})
	case errors.As(err, &ex):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "EEXIST", "satellite": ex.Sat})
	default:
		var ve *store.ValidationError
		if errors.As(err, &ve) || errors.Is(err, store.ErrNotFound) {
			storeErr(w, err)
			return
		}
		writeErr(w, err)
	}
}

func noradParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("norad"))
	if err != nil || n <= 0 || n > 999_999 {
		badRequest(w, "norad must be a positive NORAD catalog number")
		return 0, false
	}
	return n, true
}

// --- station ------------------------------------------------------------------

func (s *Server) getStation(w http.ResponseWriter, _ *http.Request) {
	st, err := s.store.Station()
	if err != nil {
		satErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) putStation(w http.ResponseWriter, r *http.Request) {
	var st store.Station
	if !decode(w, r, &st) {
		return
	}
	st, err := s.store.PutStation(st)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.passes.clear()
	s.changed("station", "updated", 0)
	writeJSON(w, 200, st)
}

// --- catalog ------------------------------------------------------------------

func boolQ(r *http.Request, name string) bool {
	v := strings.ToLower(r.URL.Query().Get(name))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func (s *Server) listCatalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := satdb.Filter{
		Q: q.Get("q"), IC910: boolQ(r, "ic910"), RXOnly: boolQ(r, "rx"), Alive: boolQ(r, "alive"),
		Status: q.Get("status"), Type: q.Get("type"), Mode: q.Get("mode"), Band: q.Get("band"),
		HasTLE: boolQ(r, "has_tle"), Mine: boolQ(r, "mine"),
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	if f.Mode != "" && f.Mode != "fm" && f.Mode != "ssb" && f.Mode != "cw" && f.Mode != "data" {
		badRequest(w, "mode must be fm, ssb, cw or data")
		return
	}
	entries, total := s.sats.Query(f)
	writeJSON(w, 200, map[string]any{"total": total, "offset": f.Offset, "satellites": entries})
}

func (s *Server) catalogStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.sats.Status())
}

func (s *Server) syncCatalog(w http.ResponseWriter, r *http.Request) {
	what := r.URL.Query().Get("what")
	if what == "" {
		what = "all"
	}
	if what != "all" && what != "catalog" && what != "tle" {
		badRequest(w, "what must be all, catalog or tle")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := s.sats.Sync(ctx, what)
	if err != nil {
		if errors.Is(err, satdb.ErrOffline) {
			satErr(w, err)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "EUPSTREAM", "results": res,
			"status": s.sats.Status()})
		return
	}
	s.passes.clear()
	writeJSON(w, 200, map[string]any{"results": res, "status": s.sats.Status()})
}

func (s *Server) getCatalogEntry(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	e, ok := s.sats.Entry(n)
	if !ok {
		writeJSON(w, 404, errorBody{Error: "not in the SatNOGS catalog (sync first?)", Code: "ENOENT"})
		return
	}
	writeJSON(w, 200, e)
}

// catalogChannels previews the channels adding (or updating from) SatNOGS
// would give a satellite: transponders first, then listen-only channels.
func (s *Server) catalogChannels(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	sat, skipped, ok := s.sats.Preview(n)
	if !ok {
		writeJSON(w, 404, errorBody{Error: "not in the SatNOGS catalog (sync first?)", Code: "ENOENT"})
		return
	}
	writeJSON(w, 200, map[string]any{"norad_id": n, "name": sat.Name, "transponders": sat.Transponders, "skipped": skipped})
}

func (s *Server) addFromCatalog(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	sat, created, skipped, err := s.sats.AddToMine(n, boolQ(r, "replace"))
	if err != nil {
		satErr(w, err)
		return
	}
	// Satellites outside CelesTrak's amateur group have no elements yet.
	tle := "stored"
	if _, ok := s.sats.TLE(n); !ok {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		got, err := s.sats.FetchTLE(ctx, n)
		cancel()
		switch {
		case got:
			tle = "fetched"
			s.passes.clear()
		case err != nil:
			tle = "unavailable: " + err.Error()
		default:
			tle = "unavailable: CelesTrak has no elements for this satellite"
		}
	}
	status := 200
	if created {
		status = http.StatusCreated
	}
	s.changed("satellite", map[bool]string{true: "created", false: "updated"}[created], sat.ID)
	writeJSON(w, status, map[string]any{"satellite": sat, "created": created, "skipped": skipped, "tle": tle})
}

// --- orbital elements ---------------------------------------------------------------

func (s *Server) getTLE(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	t, ok := s.sats.TLE(n)
	if !ok {
		satErr(w, satdb.ErrNoTLE)
		return
	}
	writeJSON(w, 200, t)
}

// putTLE stores a pasted element set: text/plain (2 or 3 lines) or JSON
// {"tle":"..."}.
func (s *Server) putTLE(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<10))
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	text := string(b)
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		var body struct {
			TLE string `json:"tle"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			badRequest(w, "invalid JSON body: "+err.Error())
			return
		}
		text = body.TLE
	}
	t, err := s.sats.SetTLE(text)
	if err != nil {
		satErr(w, err)
		return
	}
	s.passes.clear()
	writeJSON(w, 200, t)
}

func (s *Server) deleteTLE(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	if err := s.sats.DeleteTLE(n); err != nil {
		satErr(w, err)
		return
	}
	s.passes.clear()
	w.WriteHeader(http.StatusNoContent)
}

// --- favourites ---------------------------------------------------------------------

func (s *Server) putFavorite(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Favorite bool `json:"favorite"`
	}
	if !decode(w, r, &body) {
		return
	}
	sat, err := s.store.SetFavorite(id, body.Favorite)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("satellite", "updated", id)
	writeJSON(w, 200, sat)
}

// --- passes ---------------------------------------------------------------------------

// passCache keeps each satellite's predicted passes until the station or its
// elements change or the window runs out.
type passCache struct {
	mu sync.Mutex
	m  map[int]cachedPasses
}

type cachedPasses struct {
	station orbit.Station
	epoch   time.Time
	from    time.Time
	to      time.Time
	passes  []orbit.Pass
}

func newPassCache() *passCache { return &passCache{m: map[int]cachedPasses{}} }

func (c *passCache) clear() {
	c.mu.Lock()
	c.m = map[int]cachedPasses{}
	c.mu.Unlock()
}

// get returns the passes of o with LOS after now and AOS before now+window.
func (c *passCache) get(o *orbit.Sat, st orbit.Station, now time.Time, window time.Duration) ([]orbit.Pass, error) {
	c.mu.Lock()
	e, ok := c.m[o.NoradID]
	c.mu.Unlock()
	if !ok || e.station != st || !e.epoch.Equal(o.Epoch) || e.from.After(now) || e.to.Before(now.Add(window)) {
		from := now.Add(-time.Minute)
		to := now.Add(window + 12*time.Hour)
		ps, err := o.Passes(st, from, to, 0)
		if err != nil {
			return nil, err
		}
		e = cachedPasses{station: st, epoch: o.Epoch, from: from, to: to, passes: ps}
		c.mu.Lock()
		c.m[o.NoradID] = e
		c.mu.Unlock()
	}
	var out []orbit.Pass
	for _, p := range e.passes {
		if p.LOS.After(now) && p.AOS.Before(now.Add(window)) {
			p.InProgress = !p.AOS.After(now)
			out = append(out, p)
		}
	}
	return out, nil
}

// PassEntry is a predicted pass of one of my satellites.
type PassEntry struct {
	orbit.Pass
	SatelliteID int64  `json:"satellite_id,omitempty"`
	Satellite   string `json:"satellite"`
	Favorite    bool   `json:"favorite,omitempty"`
}

func floatQ(r *http.Request, name string, def, lo, hi float64) (float64, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil && f >= lo && f <= hi
}

// targets resolves ?norad=1,2 (default: my active satellites with a NORAD
// number; ?favorites=1 narrows to favourites).
func (s *Server) targets(r *http.Request) (map[int]store.Satellite, error) {
	mine, err := s.store.Satellites()
	if err != nil {
		return nil, err
	}
	byNorad := map[int]store.Satellite{}
	for _, m := range mine {
		if _, dup := byNorad[m.NoradID]; m.NoradID > 0 && !dup {
			byNorad[m.NoradID] = m
		}
	}
	out := map[int]store.Satellite{}
	if list := r.URL.Query().Get("norad"); list != "" {
		for _, f := range strings.Split(list, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil || n <= 0 {
				return nil, &store.ValidationError{Msg: "norad must be a comma-separated list of NORAD numbers"}
			}
			sat, ok := byNorad[n]
			if !ok {
				sat = store.Satellite{NoradID: n}
				if e, ok := s.sats.Entry(n); ok {
					sat.Name = satdb.SatelliteName(e.CatalogSatellite)
				} else if t, ok := s.sats.TLE(n); ok && t.Name != "" {
					sat.Name = t.Name
				} else {
					sat.Name = "NORAD " + strconv.Itoa(n)
				}
			}
			out[n] = sat
		}
		return out, nil
	}
	favs := boolQ(r, "favorites")
	for n, m := range byNorad {
		if m.Status == "active" && (!favs || m.Favorite) {
			out[n] = m
		}
	}
	return out, nil
}

func (s *Server) getPasses(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Station()
	if err != nil {
		satErr(w, err)
		return
	}
	hours, ok := floatQ(r, "hours", 24, 0.1, 72)
	if !ok {
		badRequest(w, "hours must be between 0.1 and 72")
		return
	}
	minEl, ok := floatQ(r, "min_el", st.MinEl, 0, 90)
	if !ok {
		badRequest(w, "min_el must be between 0 and 90")
		return
	}
	targets, err := s.targets(r)
	if err != nil {
		storeErr(w, err)
		return
	}
	now := time.Now().UTC()
	out := []PassEntry{}
	missing := map[string]string{}
	for n, sat := range targets {
		o, err := s.sats.Orbit(n)
		if err != nil {
			missing[sat.Name] = err.Error()
			continue
		}
		ps, err := s.passes.get(o, st.Orbit(), now, time.Duration(hours*float64(time.Hour)))
		if err != nil {
			missing[sat.Name] = err.Error()
			continue
		}
		for _, p := range ps {
			if p.MaxEl >= minEl {
				p.Name = sat.Name
				out = append(out, PassEntry{Pass: p, SatelliteID: sat.ID, Satellite: sat.Name, Favorite: sat.Favorite})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AOS.Before(out[j].AOS) })
	writeJSON(w, 200, map[string]any{"station": st, "now": now, "hours": hours, "min_el": minEl, "passes": out,
		"unavailable": missing})
}

// --- positions / orbit / track --------------------------------------------------------

// Position is a satellite's live position for the map.
type Position struct {
	NoradID      int        `json:"norad_id"`
	SatelliteID  int64      `json:"satellite_id,omitempty"`
	Name         string     `json:"name"`
	Favorite     bool       `json:"favorite,omitempty"`
	Look         orbit.Look `json:"look"`
	FootprintDeg float64    `json:"footprint_deg"`
}

func (s *Server) stationOrZero() (orbit.Station, bool) {
	st, err := s.store.Station()
	if err != nil {
		return orbit.Station{}, false
	}
	return st.Orbit(), true
}

func (s *Server) getPositions(w http.ResponseWriter, r *http.Request) {
	targets, err := s.targets(r)
	if err != nil {
		storeErr(w, err)
		return
	}
	st, hasStation := s.stationOrZero()
	now := time.Now().UTC()
	out := []Position{}
	for n, sat := range targets {
		o, err := s.sats.Orbit(n)
		if err != nil {
			continue
		}
		l, err := o.Look(st, now)
		if err != nil {
			continue
		}
		out = append(out, Position{NoradID: n, SatelliteID: sat.ID, Name: sat.Name, Favorite: sat.Favorite, Look: l,
			FootprintDeg: orbit.FootprintDeg(l.AltKm)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, 200, map[string]any{"time": now, "has_station": hasStation, "positions": out})
}

// Doppler is the shift on one transponder at this moment.
type Doppler struct {
	TransponderID   int64  `json:"transponder_id"`
	Transponder     string `json:"transponder"`
	DownlinkHz      uint64 `json:"downlink_hz"` // Doppler-corrected (centre of a passband)
	UplinkHz        uint64 `json:"uplink_hz"`
	DownlinkShiftHz int64  `json:"downlink_shift_hz"`
	UplinkShiftHz   int64  `json:"uplink_shift_hz"`
}

func (s *Server) getOrbit(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	o, err := s.sats.Orbit(n)
	if err != nil {
		satErr(w, err)
		return
	}
	t := time.Now().UTC()
	if v := r.URL.Query().Get("t"); v != "" {
		if t, err = time.Parse(time.RFC3339, v); err != nil {
			badRequest(w, "t must be an RFC 3339 time")
			return
		}
	}
	st, hasStation := s.stationOrZero()
	l, err := o.Look(st, t)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"norad_id": n, "name": o.Name, "look": l, "footprint_deg": orbit.FootprintDeg(l.AltKm),
		"period_min": o.PeriodMinutes(), "tle_epoch": o.Epoch, "has_station": hasStation}
	// Doppler as the tracker would set the radio now: live while in view,
	// the AOS value while below the horizon (the radio is parked there).
	rr := l.RangeRateKmS
	if hasStation {
		if ps, err := s.passes.get(o, st, t, 48*time.Hour); err == nil && len(ps) > 0 {
			out["next_pass"] = ps[0]
			if l.El <= 0 {
				if aos, err := o.Look(st, ps[0].AOS); err == nil {
					out["aos_look"] = aos
					rr = aos.RangeRateKmS
				}
			}
		}
	}
	if sat, err := s.store.SatelliteByNorad(n); err == nil && hasStation {
		ds := []Doppler{}
		for _, tp := range sat.Transponders {
			up, down := tp.Tune(0)
			d := Doppler{TransponderID: tp.ID, Transponder: tp.Name,
				DownlinkHz: uint64(orbit.Doppler(float64(down), rr) + 0.5),
				UplinkHz:   uint64(orbit.UplinkFor(float64(up), rr) + 0.5)}
			d.DownlinkShiftHz, d.UplinkShiftHz = int64(d.DownlinkHz)-int64(down), int64(d.UplinkHz)-int64(up)
			ds = append(ds, d)
		}
		out["satellite_id"], out["satellite"], out["doppler"] = sat.ID, sat.Name, ds
	}
	writeJSON(w, 200, out)
}

// getTrack samples the ground track / sky track. Default: one orbit from now
// every 30 s. ?pass=1 samples the current or next pass (AOS..LOS, 10 s) for
// a polar plot; ?from, ?to (RFC 3339) and ?step (e.g. 20s) override.
func (s *Server) getTrack(w http.ResponseWriter, r *http.Request) {
	n, ok := noradParam(w, r)
	if !ok {
		return
	}
	o, err := s.sats.Orbit(n)
	if err != nil {
		satErr(w, err)
		return
	}
	q := r.URL.Query()
	st, hasStation := s.stationOrZero()
	now := time.Now().UTC()
	from, to, step := now.Add(-10*time.Minute), now.Add(time.Duration(o.PeriodMinutes()*float64(time.Minute))), 30*time.Second
	var pass *orbit.Pass
	if boolQ(r, "pass") {
		if !hasStation {
			satErr(w, store.ErrNoStation)
			return
		}
		ps, err := s.passes.get(o, st, now, 48*time.Hour)
		if err != nil || len(ps) == 0 {
			writeJSON(w, 404, errorBody{Error: "no pass in the next 48 hours", Code: "ENOPASS"})
			return
		}
		pass = &ps[0]
		from, to, step = pass.AOS, pass.LOS, 10*time.Second
	}
	parse := func(name string, dst *time.Time) bool {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				badRequest(w, name+" must be an RFC 3339 time")
				return false
			}
			*dst = t
		}
		return true
	}
	if !parse("from", &from) || !parse("to", &to) {
		return
	}
	if v := q.Get("step"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			badRequest(w, "step must be a duration of at least 1s (e.g. 30s)")
			return
		}
		step = d
	}
	pts, err := o.Track(st, from, to, step)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	out := map[string]any{"norad_id": n, "from": from, "to": to, "step_s": step.Seconds(), "points": pts,
		"has_station": hasStation}
	if pass != nil {
		out["pass"] = pass
	}
	writeJSON(w, 200, out)
}

// --- tracker ----------------------------------------------------------------------------

func (s *Server) getTracking(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.tracker.Status())
}

func (s *Server) startTracking(w http.ResponseWriter, r *http.Request) {
	var cfg tracker.Config
	if !decode(w, r, &cfg) {
		return
	}
	st, err := s.tracker.Start(cfg)
	if err != nil {
		satErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) tuneTracking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DownlinkHz uint64 `json:"downlink_hz"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.DownlinkHz == 0 {
		badRequest(w, "downlink_hz is required")
		return
	}
	st, err := s.tracker.Tune(body.DownlinkHz)
	if err != nil {
		satErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) resumeTracking(w http.ResponseWriter, _ *http.Request) {
	st, err := s.tracker.Resume()
	if err != nil {
		satErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

// syncTracking re-centres the session (middle of the passband / nominal FM
// frequency), re-sends both frequencies and resumes a paused session.
func (s *Server) syncTracking(w http.ResponseWriter, _ *http.Request) {
	st, err := s.tracker.Sync()
	if err != nil {
		satErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) stopTracking(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, s.tracker.Stop())
}
