package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CatalogSatellite is one satellite of the SatNOGS DB mirror (read-only for
// users; replaced by every catalog sync).
type CatalogSatellite struct {
	NoradID      int                  `json:"norad_id"`
	SatID        string               `json:"sat_id,omitempty"`
	Name         string               `json:"name"`
	Names        string               `json:"names,omitempty"` // other designations, e.g. "AO-91, RADFXSAT"
	Status       string               `json:"status"`          // in orbit, future, re-entered
	Operator     string               `json:"operator,omitempty"`
	Countries    string               `json:"countries,omitempty"`
	Website      string               `json:"website,omitempty"`
	Launched     string               `json:"launched,omitempty"`
	Updated      string               `json:"updated,omitempty"`
	Transmitters []CatalogTransmitter `json:"transmitters"`
}

// CatalogTransmitter is one SatNOGS transmitter (a downlink, optionally with
// an uplink: a transceiver or transponder). Frequencies are Hz; 0 = none.
type CatalogTransmitter struct {
	UUID          string  `json:"uuid"`
	NoradID       int     `json:"norad_id"`
	Description   string  `json:"description"`
	Type          string  `json:"type"` // Transmitter, Transceiver, Transponder
	Alive         bool    `json:"alive"`
	Status        string  `json:"status"` // active, inactive
	UplinkLow     uint64  `json:"uplink_low,omitempty"`
	UplinkHigh    uint64  `json:"uplink_high,omitempty"`
	DownlinkLow   uint64  `json:"downlink_low,omitempty"`
	DownlinkHigh  uint64  `json:"downlink_high,omitempty"`
	DownlinkDrift int64   `json:"downlink_drift,omitempty"` // parts per billion
	Mode          string  `json:"mode,omitempty"`
	UplinkMode    string  `json:"uplink_mode,omitempty"`
	Invert        bool    `json:"invert,omitempty"`
	Baud          float64 `json:"baud,omitempty"`
	Service       string  `json:"service,omitempty"`
	Updated       string  `json:"updated,omitempty"`
}

// ReplaceCatalog swaps the whole SatNOGS mirror in one transaction.
func (s *Store) ReplaceCatalog(sats []CatalogSatellite) error {
	return s.tx(func(q querier) error {
		ctx := context.Background()
		for _, t := range []string{"catalog_transmitters", "catalog_satellites"} {
			if _, err := q.ExecContext(ctx, `DELETE FROM `+t); err != nil {
				return err
			}
		}
		for _, c := range sats {
			if _, err := q.ExecContext(ctx, `INSERT INTO catalog_satellites (norad_id, sat_id, name, names, status, operator,
				countries, website, launched, updated) VALUES (?,?,?,?,?,?,?,?,?,?)`, c.NoradID, c.SatID, c.Name, c.Names,
				c.Status, c.Operator, c.Countries, c.Website, c.Launched, c.Updated); err != nil {
				return err
			}
			for _, t := range c.Transmitters {
				if _, err := q.ExecContext(ctx, `INSERT INTO catalog_transmitters (uuid, norad_id, description, type, alive,
					status, uplink_low, uplink_high, downlink_low, downlink_high, downlink_drift, mode, uplink_mode, invert,
					baud, service, updated) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
					ON CONFLICT(uuid) DO NOTHING`, t.UUID, c.NoradID, t.Description, t.Type, t.Alive, t.Status, t.UplinkLow,
					t.UplinkHigh, t.DownlinkLow, t.DownlinkHigh, t.DownlinkDrift, t.Mode, t.UplinkMode, t.Invert, t.Baud,
					t.Service, t.Updated); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Catalog returns the whole SatNOGS mirror, sorted by name.
func (s *Store) Catalog() ([]CatalogSatellite, error) {
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `SELECT norad_id, sat_id, name, names, status, operator, countries, website,
		launched, updated FROM catalog_satellites ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	var out []CatalogSatellite
	idx := map[int]int{}
	for rows.Next() {
		var c CatalogSatellite
		if err := rows.Scan(&c.NoradID, &c.SatID, &c.Name, &c.Names, &c.Status, &c.Operator, &c.Countries, &c.Website,
			&c.Launched, &c.Updated); err != nil {
			rows.Close()
			return nil, err
		}
		c.Transmitters = []CatalogTransmitter{}
		idx[c.NoradID] = len(out)
		out = append(out, c)
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT uuid, norad_id, description, type, alive, status, uplink_low, uplink_high,
		downlink_low, downlink_high, downlink_drift, mode, uplink_mode, invert, baud, service, updated
		FROM catalog_transmitters ORDER BY norad_id, downlink_low, uuid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t CatalogTransmitter
		if err := rows.Scan(&t.UUID, &t.NoradID, &t.Description, &t.Type, &t.Alive, &t.Status, &t.UplinkLow, &t.UplinkHigh,
			&t.DownlinkLow, &t.DownlinkHigh, &t.DownlinkDrift, &t.Mode, &t.UplinkMode, &t.Invert, &t.Baud, &t.Service,
			&t.Updated); err != nil {
			return nil, err
		}
		if i, ok := idx[t.NoradID]; ok {
			out[i].Transmitters = append(out[i].Transmitters, t)
		}
	}
	if out == nil {
		out = []CatalogSatellite{}
	}
	return out, rows.Err()
}

// TLE is a stored two-line element set.
type TLE struct {
	NoradID   int       `json:"norad_id" yaml:"norad_id"`
	Name      string    `json:"name,omitempty" yaml:"name,omitempty"`
	Line1     string    `json:"line1" yaml:"line1"`
	Line2     string    `json:"line2" yaml:"line2"`
	Epoch     time.Time `json:"epoch" yaml:"epoch"`
	Source    string    `json:"source" yaml:"source"` // celestrak, manual, import
	FetchedAt time.Time `json:"fetched_at" yaml:"fetched_at"`
}

// PutTLEs inserts or replaces element sets. An older epoch never replaces a
// newer one unless the new set was entered by hand.
func (s *Store) PutTLEs(tles []TLE) (int, error) {
	n := 0
	err := s.tx(func(q querier) error {
		ctx := context.Background()
		for _, t := range tles {
			res, err := q.ExecContext(ctx, `INSERT INTO tles (norad_id, name, line1, line2, epoch, source, fetched_at)
				VALUES (?,?,?,?,?,?,?)
				ON CONFLICT(norad_id) DO UPDATE SET name=excluded.name, line1=excluded.line1, line2=excluded.line2,
					epoch=excluded.epoch, source=excluded.source, fetched_at=excluded.fetched_at
				WHERE excluded.epoch >= tles.epoch OR excluded.source = 'manual'`,
				t.NoradID, t.Name, t.Line1, t.Line2, t.Epoch.UTC().Format(time.RFC3339Nano), t.Source,
				t.FetchedAt.UTC().Format(time.RFC3339))
			if err != nil {
				return err
			}
			if c, _ := res.RowsAffected(); c > 0 {
				n++
			}
		}
		return nil
	})
	return n, err
}

// TLEs returns every stored element set.
func (s *Store) TLEs() ([]TLE, error) {
	rows, err := s.db.Query(`SELECT norad_id, name, line1, line2, epoch, source, fetched_at FROM tles ORDER BY norad_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TLE{}
	for rows.Next() {
		t, err := scanTLE(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TLEFor returns the element set of one satellite.
func (s *Store) TLEFor(norad int) (TLE, error) {
	t, err := scanTLE(s.db.QueryRow(`SELECT norad_id, name, line1, line2, epoch, source, fetched_at FROM tles WHERE norad_id=?`, norad))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// DeleteTLE removes one element set.
func (s *Store) DeleteTLE(norad int) error {
	res, err := s.db.Exec(`DELETE FROM tles WHERE norad_id=?`, norad)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanTLE(sc interface{ Scan(...any) error }) (TLE, error) {
	var t TLE
	var epoch, fetched string
	if err := sc.Scan(&t.NoradID, &t.Name, &t.Line1, &t.Line2, &epoch, &t.Source, &fetched); err != nil {
		return t, err
	}
	t.Epoch, _ = time.Parse(time.RFC3339Nano, epoch)
	t.FetchedAt, _ = time.Parse(time.RFC3339, fetched)
	return t, nil
}

// SyncStatus records the last attempt to refresh one external source.
type SyncStatus struct {
	What      string    `json:"what"`
	SyncedAt  time.Time `json:"synced_at,omitzero"` // last success
	Attempted time.Time `json:"attempted,omitzero"`
	OK        bool      `json:"ok"`
	Message   string    `json:"message,omitempty"`
	Count     int       `json:"count"`
}

// PutSyncStatus stores a sync attempt. On failure the last success time and
// count are kept.
func (s *Store) PutSyncStatus(st SyncStatus) error {
	ts := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`INSERT INTO sync_status (what, synced_at, attempted, ok, message, count) VALUES (?,?,?,?,?,?)
		ON CONFLICT(what) DO UPDATE SET attempted=excluded.attempted, ok=excluded.ok, message=excluded.message,
			synced_at=CASE WHEN excluded.ok THEN excluded.synced_at ELSE sync_status.synced_at END,
			count=CASE WHEN excluded.ok THEN excluded.count ELSE sync_status.count END`,
		st.What, ts(st.SyncedAt), ts(st.Attempted), st.OK, st.Message, st.Count)
	return err
}

// SyncStatuses returns every recorded sync, keyed by what.
func (s *Store) SyncStatuses() (map[string]SyncStatus, error) {
	rows, err := s.db.Query(`SELECT what, synced_at, attempted, ok, message, count FROM sync_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]SyncStatus{}
	for rows.Next() {
		var st SyncStatus
		var synced, attempted string
		if err := rows.Scan(&st.What, &synced, &attempted, &st.OK, &st.Message, &st.Count); err != nil {
			return nil, err
		}
		st.SyncedAt, _ = time.Parse(time.RFC3339, synced)
		st.Attempted, _ = time.Parse(time.RFC3339, attempted)
		out[st.What] = st
	}
	return out, rows.Err()
}
