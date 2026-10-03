// Package store persists radio-ctl's operating data — the satellite catalog
// (satellites and their transponders), repeaters, simplex channels and UI
// settings — in a single SQLite file, with YAML export/import for backups
// and sharing. It uses a pure-Go SQLite driver, so no C toolchain is needed.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Store is an open database.
type Store struct {
	db *sql.DB
}

// migrations are applied in order; the database records how many ran in
// PRAGMA user_version.
var migrations = []string{
	`CREATE TABLE satellites (
		id       INTEGER PRIMARY KEY,
		name     TEXT NOT NULL UNIQUE COLLATE NOCASE,
		norad_id INTEGER NOT NULL DEFAULT 0,
		status   TEXT NOT NULL DEFAULT 'active',
		notes    TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE transponders (
		id               INTEGER PRIMARY KEY,
		satellite_id     INTEGER NOT NULL REFERENCES satellites(id) ON DELETE CASCADE,
		name             TEXT NOT NULL,
		type             TEXT NOT NULL,
		uplink_low_hz    INTEGER NOT NULL,
		uplink_high_hz   INTEGER NOT NULL,
		downlink_low_hz  INTEGER NOT NULL,
		downlink_high_hz INTEGER NOT NULL,
		uplink_mode      TEXT NOT NULL,
		downlink_mode    TEXT NOT NULL,
		tone_hz          REAL NOT NULL DEFAULT 0,
		uplink_band      TEXT NOT NULL DEFAULT 'Sub',
		notes            TEXT NOT NULL DEFAULT '',
		UNIQUE (satellite_id, name)
	);
	CREATE TABLE repeaters (
		id        INTEGER PRIMARY KEY,
		name      TEXT NOT NULL UNIQUE COLLATE NOCASE,
		callsign  TEXT NOT NULL DEFAULT '',
		output_hz INTEGER NOT NULL,
		shift     TEXT NOT NULL,
		offset_hz INTEGER NOT NULL,
		tone_mode TEXT NOT NULL,
		tone_hz   REAL NOT NULL DEFAULT 0,
		band      TEXT NOT NULL DEFAULT '',
		narrow    INTEGER NOT NULL DEFAULT 0,
		memory    INTEGER NOT NULL DEFAULT 0,
		location  TEXT NOT NULL DEFAULT '',
		notes     TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE simplex (
		id      INTEGER PRIMARY KEY,
		name    TEXT NOT NULL UNIQUE COLLATE NOCASE,
		freq_hz INTEGER NOT NULL,
		mode    TEXT NOT NULL,
		band    TEXT NOT NULL DEFAULT '',
		memory  INTEGER NOT NULL DEFAULT 0,
		notes   TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	// 2: satellite tracking — favourites and provenance, the SatNOGS catalog
	// mirror, orbital elements and sync bookkeeping.
	`ALTER TABLE satellites ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE satellites ADD COLUMN source TEXT NOT NULL DEFAULT 'manual';
	ALTER TABLE transponders ADD COLUMN satnogs_uuid TEXT NOT NULL DEFAULT '';
	CREATE TABLE catalog_satellites (
		norad_id  INTEGER PRIMARY KEY,
		sat_id    TEXT NOT NULL DEFAULT '',
		name      TEXT NOT NULL,
		names     TEXT NOT NULL DEFAULT '',
		status    TEXT NOT NULL DEFAULT '',
		operator  TEXT NOT NULL DEFAULT '',
		countries TEXT NOT NULL DEFAULT '',
		website   TEXT NOT NULL DEFAULT '',
		launched  TEXT NOT NULL DEFAULT '',
		updated   TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE catalog_transmitters (
		uuid           TEXT PRIMARY KEY,
		norad_id       INTEGER NOT NULL,
		description    TEXT NOT NULL DEFAULT '',
		type           TEXT NOT NULL DEFAULT '',
		alive          INTEGER NOT NULL DEFAULT 0,
		status         TEXT NOT NULL DEFAULT '',
		uplink_low     INTEGER NOT NULL DEFAULT 0,
		uplink_high    INTEGER NOT NULL DEFAULT 0,
		downlink_low   INTEGER NOT NULL DEFAULT 0,
		downlink_high  INTEGER NOT NULL DEFAULT 0,
		downlink_drift INTEGER NOT NULL DEFAULT 0,
		mode           TEXT NOT NULL DEFAULT '',
		uplink_mode    TEXT NOT NULL DEFAULT '',
		invert         INTEGER NOT NULL DEFAULT 0,
		baud           REAL NOT NULL DEFAULT 0,
		service        TEXT NOT NULL DEFAULT '',
		updated        TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX catalog_transmitters_norad ON catalog_transmitters(norad_id);
	CREATE TABLE tles (
		norad_id   INTEGER PRIMARY KEY,
		name       TEXT NOT NULL DEFAULT '',
		line1      TEXT NOT NULL,
		line2      TEXT NOT NULL,
		epoch      TEXT NOT NULL,
		source     TEXT NOT NULL,
		fetched_at TEXT NOT NULL
	);
	CREATE TABLE sync_status (
		what      TEXT PRIMARY KEY,
		synced_at TEXT NOT NULL DEFAULT '',
		attempted TEXT NOT NULL DEFAULT '',
		ok        INTEGER NOT NULL DEFAULT 0,
		message   TEXT NOT NULL DEFAULT '',
		count     INTEGER NOT NULL DEFAULT 0
	);`,
	// 3: where each transponder's CTCSS tone came from.
	`ALTER TABLE transponders ADD COLUMN tone_source TEXT NOT NULL DEFAULT '';
	UPDATE transponders SET tone_source = 'manual' WHERE tone_hz != 0;`,
	// 4: APRS station database, position history and messages (ADR-0001).
	`CREATE TABLE aprs_stations (
		call         TEXT PRIMARY KEY,
		last_heard   TEXT NOT NULL,
		first_heard  TEXT NOT NULL,
		packets      INTEGER NOT NULL DEFAULT 0,
		channel      INTEGER NOT NULL DEFAULT 0,
		via          TEXT NOT NULL DEFAULT '',
		path         TEXT NOT NULL DEFAULT '',
		type         TEXT NOT NULL DEFAULT '',
		lat          REAL,
		lon          REAL,
		pos_time     TEXT NOT NULL DEFAULT '',
		symbol       TEXT NOT NULL DEFAULT '',
		course       INTEGER,
		speed_kmh    REAL,
		altitude_m   REAL,
		comment      TEXT NOT NULL DEFAULT '',
		status       TEXT NOT NULL DEFAULT '',
		weather      TEXT NOT NULL DEFAULT '',
		owner        TEXT NOT NULL DEFAULT '',
		killed       INTEGER NOT NULL DEFAULT 0,
		last_raw     TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX aprs_stations_heard ON aprs_stations(last_heard);
	CREATE TABLE aprs_positions (
		call       TEXT NOT NULL,
		t          TEXT NOT NULL,
		lat        REAL NOT NULL,
		lon        REAL NOT NULL,
		course     INTEGER,
		speed_kmh  REAL,
		altitude_m REAL
	);
	CREATE INDEX aprs_positions_call ON aprs_positions(call, t);
	CREATE INDEX aprs_positions_t ON aprs_positions(t);
	CREATE TABLE aprs_messages (
		id         INTEGER PRIMARY KEY,
		t          TEXT NOT NULL,
		direction  TEXT NOT NULL,
		src        TEXT NOT NULL,
		dst        TEXT NOT NULL,
		text       TEXT NOT NULL,
		msgid      TEXT NOT NULL DEFAULT '',
		kind       TEXT NOT NULL DEFAULT 'message',
		state      TEXT NOT NULL,
		tries      INTEGER NOT NULL DEFAULT 0,
		next_try   TEXT NOT NULL DEFAULT '',
		updated    TEXT NOT NULL,
		channel    INTEGER NOT NULL DEFAULT 0,
		reason     TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX aprs_messages_peer ON aprs_messages(src, dst, t);
	CREATE INDEX aprs_messages_state ON aprs_messages(state);`,
}

// Open opens (creating if needed) the database at path and migrates it.
// fresh reports whether the database was created by this call, so the caller
// can seed or import initial data. ":memory:" gives a private in-memory store.
func Open(path string) (st *Store, fresh bool, err error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, false, err
		}
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, false, err
	}
	db.SetMaxOpenConns(1) // one writer; the daemon's load is tiny
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		db.Close()
		return nil, false, fmt.Errorf("store: open %s: %w", path, err)
	}
	if version > len(migrations) {
		db.Close()
		return nil, false, fmt.Errorf("store: %s was written by a newer radio-ctl (schema %d)", path, version)
	}
	for i := version; i < len(migrations); i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			db.Close()
			return nil, false, fmt.Errorf("store: migration %d: %w", i+1, err)
		}
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			db.Close()
			return nil, false, err
		}
	}
	return &Store{db: db}, version == 0, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

type querier interface {
	QueryContext(ctx context.Context, q string, a ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, a ...any) *sql.Row
	ExecContext(ctx context.Context, q string, a ...any) (sql.Result, error)
}

// tx runs fn in a transaction.
func (s *Store) tx(fn func(q querier) error) error {
	t, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(t); err != nil {
		t.Rollback()
		return err
	}
	return t.Commit()
}

// conflict converts a UNIQUE violation into a ValidationError.
func conflict(err error, what, name string) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: transponders") {
		return invalid("transponder names must be unique within %q (to swap two names, rename one first)", name)
	}
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return invalid("%s %q already exists", what, name)
	}
	return err
}

// --- satellites ---------------------------------------------------------------

const satCols = `id, name, norad_id, status, notes, favorite, source`
const tpCols = `id, name, type, uplink_low_hz, uplink_high_hz, downlink_low_hz, downlink_high_hz, uplink_mode, downlink_mode, tone_hz, uplink_band, notes, satnogs_uuid, tone_source`

func scanTransponders(ctx context.Context, q querier, satID int64) ([]Transponder, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+tpCols+` FROM transponders WHERE satellite_id = ? ORDER BY id`, satID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Transponder{}
	for rows.Next() {
		var t Transponder
		if err := rows.Scan(&t.ID, &t.Name, &t.Type, &t.UplinkLowHz, &t.UplinkHighHz, &t.DownlinkLowHz,
			&t.DownlinkHighHz, &t.UplinkMode, &t.DownlinkMode, &t.ToneHz, &t.UplinkBand, &t.Notes, &t.SatnogsUUID, &t.ToneSource); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Satellites lists the catalog sorted by name, transponders included.
func (s *Store) Satellites() ([]Satellite, error) {
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `SELECT `+satCols+` FROM satellites ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	var out []Satellite
	for rows.Next() {
		var sat Satellite
		if err := rows.Scan(&sat.ID, &sat.Name, &sat.NoradID, &sat.Status, &sat.Notes, &sat.Favorite, &sat.Source); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, sat)
	}
	rows.Close()
	for i := range out {
		if out[i].Transponders, err = scanTransponders(ctx, s.db, out[i].ID); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []Satellite{}
	}
	return out, nil
}

// Satellite returns one satellite by ID.
func (s *Store) Satellite(id int64) (Satellite, error) {
	return s.satelliteWhere(s.db, `id = ?`, id)
}

// SatelliteByName returns one satellite by name (case-insensitive).
func (s *Store) SatelliteByName(name string) (Satellite, error) {
	return s.satelliteWhere(s.db, `name = ?`, name)
}

func (s *Store) satelliteWhere(q querier, where string, arg any) (Satellite, error) {
	ctx := context.Background()
	var sat Satellite
	err := q.QueryRowContext(ctx, `SELECT `+satCols+` FROM satellites WHERE `+where, arg).
		Scan(&sat.ID, &sat.Name, &sat.NoradID, &sat.Status, &sat.Notes, &sat.Favorite, &sat.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return sat, ErrNotFound
	}
	if err != nil {
		return sat, err
	}
	sat.Transponders, err = scanTransponders(ctx, q, sat.ID)
	return sat, err
}

func insertTransponders(ctx context.Context, q querier, satID int64, tps []Transponder) error {
	for _, t := range tps {
		if _, err := q.ExecContext(ctx, `INSERT INTO transponders (satellite_id, name, type, uplink_low_hz, uplink_high_hz,
			downlink_low_hz, downlink_high_hz, uplink_mode, downlink_mode, tone_hz, uplink_band, notes, satnogs_uuid, tone_source)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, satID, t.Name, t.Type, t.UplinkLowHz, t.UplinkHighHz, t.DownlinkLowHz,
			t.DownlinkHighHz, t.UplinkMode, t.DownlinkMode, t.ToneHz, t.UplinkBand, t.Notes, t.SatnogsUUID, t.ToneSource); err != nil {
			return err
		}
	}
	return nil
}

// CreateSatellite validates and stores a new satellite with its transponders.
func (s *Store) CreateSatellite(sat Satellite) (Satellite, error) {
	if err := sat.Normalize(); err != nil {
		return sat, err
	}
	var id int64
	err := s.tx(func(q querier) error { var err error; id, err = createSatellite(q, sat); return err })
	if err != nil {
		return sat, conflict(err, "satellite", sat.Name)
	}
	return s.Satellite(id)
}

func createSatellite(q querier, sat Satellite) (int64, error) {
	ctx := context.Background()
	res, err := q.ExecContext(ctx, `INSERT INTO satellites (name, norad_id, status, notes, favorite, source) VALUES (?,?,?,?,?,?)`,
		sat.Name, sat.NoradID, sat.Status, sat.Notes, sat.Favorite, sat.Source)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, insertTransponders(ctx, q, id, sat.Transponders)
}

// UpdateSatellite replaces a satellite, including its transponder list.
func (s *Store) UpdateSatellite(id int64, sat Satellite) (Satellite, error) {
	if err := sat.Normalize(); err != nil {
		return sat, err
	}
	err := s.tx(func(q querier) error { return updateSatellite(q, id, sat) })
	if err != nil {
		return sat, conflict(err, "satellite", sat.Name)
	}
	return s.Satellite(id)
}

func updateSatellite(q querier, id int64, sat Satellite) error {
	ctx := context.Background()
	res, err := q.ExecContext(ctx, `UPDATE satellites SET name=?, norad_id=?, status=?, notes=?, favorite=?, source=? WHERE id=?`,
		sat.Name, sat.NoradID, sat.Status, sat.Notes, sat.Favorite, sat.Source, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// Keep transponder IDs stable (the UI addresses them): match existing rows
	// by ID, else by name; update those in place, insert the rest, delete the
	// ones no longer listed.
	existing, err := scanTransponders(ctx, q, id)
	if err != nil {
		return err
	}
	byID, byName := map[int64]bool{}, map[string]int64{}
	for _, t := range existing {
		byID[t.ID] = true
		byName[t.Name] = t.ID
	}
	keep := map[int64]bool{}
	var fresh []Transponder
	for _, t := range sat.Transponders {
		tid := int64(0)
		if byID[t.ID] {
			tid = t.ID
		} else if n, ok := byName[t.Name]; ok && !keep[n] {
			tid = n
		}
		if tid == 0 {
			fresh = append(fresh, t)
			continue
		}
		keep[tid] = true
		if _, err := q.ExecContext(ctx, `UPDATE transponders SET name=?, type=?, uplink_low_hz=?, uplink_high_hz=?,
			downlink_low_hz=?, downlink_high_hz=?, uplink_mode=?, downlink_mode=?, tone_hz=?, uplink_band=?, notes=?, satnogs_uuid=?, tone_source=?
			WHERE id=?`, t.Name, t.Type, t.UplinkLowHz, t.UplinkHighHz, t.DownlinkLowHz, t.DownlinkHighHz,
			t.UplinkMode, t.DownlinkMode, t.ToneHz, t.UplinkBand, t.Notes, t.SatnogsUUID, t.ToneSource, tid); err != nil {
			return err
		}
	}
	for _, t := range existing {
		if !keep[t.ID] {
			if _, err := q.ExecContext(ctx, `DELETE FROM transponders WHERE id=?`, t.ID); err != nil {
				return err
			}
		}
	}
	return insertTransponders(ctx, q, id, fresh)
}

// SetFavorite marks or unmarks a satellite as a favourite.
func (s *Store) SetFavorite(id int64, on bool) (Satellite, error) {
	res, err := s.db.Exec(`UPDATE satellites SET favorite=? WHERE id=?`, on, id)
	if err != nil {
		return Satellite{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Satellite{}, ErrNotFound
	}
	return s.Satellite(id)
}

// SetSource changes where a satellite came from (see Satellite.Source).
func (s *Store) SetSource(id int64, source string) error {
	_, err := s.db.Exec(`UPDATE satellites SET source=? WHERE id=?`, source, id)
	return err
}

// MarkEdited takes a SatNOGS-sourced satellite out of automatic catalog
// updates (after a hand edit). Other sources are left as they are.
func (s *Store) MarkEdited(id int64) error {
	_, err := s.db.Exec(`UPDATE satellites SET source=? WHERE id=? AND source=?`, SourceEdited, id, SourceSatnogs)
	return err
}

// SatelliteByNorad returns the first satellite with this NORAD number.
func (s *Store) SatelliteByNorad(norad int) (Satellite, error) {
	return s.satelliteWhere(s.db, `norad_id = ? ORDER BY id LIMIT 1`, norad)
}

// DeleteSatellite removes a satellite and its transponders.
func (s *Store) DeleteSatellite(id int64) error {
	return s.deleteRow(`satellites`, id)
}

// AddTransponder appends a transponder to a satellite.
func (s *Store) AddTransponder(satID int64, t Transponder) (Satellite, error) {
	sat, err := s.Satellite(satID)
	if err != nil {
		return sat, err
	}
	sat.Transponders = append(sat.Transponders, t)
	return s.UpdateSatellite(satID, sat)
}

// UpdateTransponder replaces one transponder of a satellite.
func (s *Store) UpdateTransponder(satID, tpID int64, t Transponder) (Satellite, error) {
	sat, err := s.Satellite(satID)
	if err != nil {
		return sat, err
	}
	for i := range sat.Transponders {
		if sat.Transponders[i].ID == tpID {
			sat.Transponders[i] = t
			return s.UpdateSatellite(satID, sat)
		}
	}
	return sat, ErrNotFound
}

// DeleteTransponder removes one transponder of a satellite.
func (s *Store) DeleteTransponder(satID, tpID int64) (Satellite, error) {
	res, err := s.db.Exec(`DELETE FROM transponders WHERE satellite_id=? AND id=?`, satID, tpID)
	if err != nil {
		return Satellite{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Satellite{}, ErrNotFound
	}
	return s.Satellite(satID)
}

// Transponder returns one transponder and its satellite.
func (s *Store) Transponder(satID, tpID int64) (Satellite, Transponder, error) {
	sat, err := s.Satellite(satID)
	if err != nil {
		return sat, Transponder{}, err
	}
	for _, t := range sat.Transponders {
		if t.ID == tpID {
			return sat, t, nil
		}
	}
	return sat, Transponder{}, ErrNotFound
}

func (s *Store) deleteRow(table string, id int64) error {
	res, err := s.db.Exec(`DELETE FROM `+table+` WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- repeaters ------------------------------------------------------------------

const rptCols = `id, name, callsign, output_hz, shift, offset_hz, tone_mode, tone_hz, band, narrow, memory, location, notes`

func scanRepeater(sc interface{ Scan(...any) error }) (Repeater, error) {
	var r Repeater
	err := sc.Scan(&r.ID, &r.Name, &r.Callsign, &r.OutputHz, &r.Shift, &r.OffsetHz, &r.ToneMode, &r.ToneHz,
		&r.Band, &r.Narrow, &r.Memory, &r.Location, &r.Notes)
	return r, err
}

// Repeaters lists repeaters sorted by output frequency.
func (s *Store) Repeaters() ([]Repeater, error) {
	rows, err := s.db.Query(`SELECT ` + rptCols + ` FROM repeaters ORDER BY output_hz, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Repeater{}
	for rows.Next() {
		r, err := scanRepeater(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Repeater returns one repeater by ID.
func (s *Store) Repeater(id int64) (Repeater, error) {
	r, err := scanRepeater(s.db.QueryRow(`SELECT `+rptCols+` FROM repeaters WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// RepeaterByName returns one repeater by name.
func (s *Store) RepeaterByName(name string) (Repeater, error) {
	r, err := scanRepeater(s.db.QueryRow(`SELECT `+rptCols+` FROM repeaters WHERE name=?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// CreateRepeater validates and stores a repeater.
func (s *Store) CreateRepeater(r Repeater) (Repeater, error) {
	if err := r.Normalize(); err != nil {
		return r, err
	}
	id, err := createRepeater(s.db, r)
	if err != nil {
		return r, conflict(err, "repeater", r.Name)
	}
	return s.Repeater(id)
}

func createRepeater(q querier, r Repeater) (int64, error) {
	res, err := q.ExecContext(context.Background(), `INSERT INTO repeaters (name, callsign, output_hz, shift, offset_hz, tone_mode,
		tone_hz, band, narrow, memory, location, notes) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Name, r.Callsign, r.OutputHz, r.Shift, r.OffsetHz, r.ToneMode, r.ToneHz, r.Band, r.Narrow, r.Memory, r.Location, r.Notes)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateRepeater replaces a repeater.
func (s *Store) UpdateRepeater(id int64, r Repeater) (Repeater, error) {
	if err := r.Normalize(); err != nil {
		return r, err
	}
	if err := updateRepeater(s.db, id, r); err != nil {
		return r, conflict(err, "repeater", r.Name)
	}
	return s.Repeater(id)
}

func updateRepeater(q querier, id int64, r Repeater) error {
	res, err := q.ExecContext(context.Background(), `UPDATE repeaters SET name=?, callsign=?, output_hz=?, shift=?, offset_hz=?,
		tone_mode=?, tone_hz=?, band=?, narrow=?, memory=?, location=?, notes=? WHERE id=?`,
		r.Name, r.Callsign, r.OutputHz, r.Shift, r.OffsetHz, r.ToneMode, r.ToneHz, r.Band, r.Narrow, r.Memory, r.Location, r.Notes, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteRepeater removes a repeater.
func (s *Store) DeleteRepeater(id int64) error { return s.deleteRow(`repeaters`, id) }

// --- simplex ----------------------------------------------------------------------

const smxCols = `id, name, freq_hz, mode, band, memory, notes`

func scanSimplex(sc interface{ Scan(...any) error }) (Simplex, error) {
	var x Simplex
	err := sc.Scan(&x.ID, &x.Name, &x.FreqHz, &x.Mode, &x.Band, &x.Memory, &x.Notes)
	return x, err
}

// SimplexChannels lists simplex channels sorted by frequency.
func (s *Store) SimplexChannels() ([]Simplex, error) {
	rows, err := s.db.Query(`SELECT ` + smxCols + ` FROM simplex ORDER BY freq_hz, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Simplex{}
	for rows.Next() {
		x, err := scanSimplex(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SimplexChannel returns one simplex channel by ID.
func (s *Store) SimplexChannel(id int64) (Simplex, error) {
	x, err := scanSimplex(s.db.QueryRow(`SELECT `+smxCols+` FROM simplex WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

// SimplexByName returns one simplex channel by name.
func (s *Store) SimplexByName(name string) (Simplex, error) {
	x, err := scanSimplex(s.db.QueryRow(`SELECT `+smxCols+` FROM simplex WHERE name=?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

// CreateSimplex validates and stores a simplex channel.
func (s *Store) CreateSimplex(x Simplex) (Simplex, error) {
	if err := x.Normalize(); err != nil {
		return x, err
	}
	id, err := createSimplex(s.db, x)
	if err != nil {
		return x, conflict(err, "simplex channel", x.Name)
	}
	return s.SimplexChannel(id)
}

func createSimplex(q querier, x Simplex) (int64, error) {
	res, err := q.ExecContext(context.Background(), `INSERT INTO simplex (name, freq_hz, mode, band, memory, notes) VALUES (?,?,?,?,?,?)`,
		x.Name, x.FreqHz, x.Mode, x.Band, x.Memory, x.Notes)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateSimplex replaces a simplex channel.
func (s *Store) UpdateSimplex(id int64, x Simplex) (Simplex, error) {
	if err := x.Normalize(); err != nil {
		return x, err
	}
	if err := updateSimplex(s.db, id, x); err != nil {
		return x, conflict(err, "simplex channel", x.Name)
	}
	return s.SimplexChannel(id)
}

func updateSimplex(q querier, id int64, x Simplex) error {
	res, err := q.ExecContext(context.Background(), `UPDATE simplex SET name=?, freq_hz=?, mode=?, band=?, memory=?, notes=? WHERE id=?`,
		x.Name, x.FreqHz, x.Mode, x.Band, x.Memory, x.Notes, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSimplex removes a simplex channel.
func (s *Store) DeleteSimplex(id int64) error { return s.deleteRow(`simplex`, id) }

// --- settings -------------------------------------------------------------------------

// Settings returns all settings as JSON values.
func (s *Store) Settings() (map[string]any, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		var val any
		if err := json.Unmarshal([]byte(v), &val); err != nil {
			return nil, err
		}
		out[k] = val
	}
	return out, rows.Err()
}

// PutSettings merges values into the settings; a nil value deletes the key.
func (s *Store) PutSettings(vals map[string]any) (map[string]any, error) {
	err := s.tx(func(q querier) error { return putSettings(q, vals) })
	if err != nil {
		return nil, err
	}
	return s.Settings()
}

func putSettings(q querier, vals map[string]any) error {
	for k, v := range vals {
		if k == "" || len(k) > 64 {
			return invalid("setting keys must be 1-64 characters")
		}
		if v == nil {
			if _, err := q.ExecContext(context.Background(), `DELETE FROM settings WHERE key=?`, k); err != nil {
				return err
			}
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return invalid("setting %q: %v", k, err)
		}
		if _, err := q.ExecContext(context.Background(), `INSERT INTO settings (key, value) VALUES (?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, string(b)); err != nil {
			return err
		}
	}
	return nil
}
