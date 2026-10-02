package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/orbit"
)

// ExportVersion is the document format version written by Export.
const ExportVersion = 1

// Document is the YAML (or JSON) backup format. IDs are not exported:
// entries are identified by name, so a document can be merged into another
// database.
type Document struct {
	Version    int            `json:"version" yaml:"version"`
	ExportedAt string         `json:"exported_at,omitempty" yaml:"exported_at,omitempty"`
	Satellites []Satellite    `json:"satellites" yaml:"satellites"`
	Repeaters  []Repeater     `json:"repeaters" yaml:"repeaters"`
	Simplex    []Simplex      `json:"simplex" yaml:"simplex"`
	Settings   map[string]any `json:"settings,omitempty" yaml:"settings,omitempty"`
	// TLEs are the orbital elements in use (so a backup restores tracking
	// without network access).
	TLEs []TLE `json:"tles,omitempty" yaml:"tles,omitempty"`
}

// Snapshot returns everything in the store as a Document.
func (s *Store) Snapshot() (Document, error) {
	doc := Document{Version: ExportVersion, ExportedAt: time.Now().UTC().Format(time.RFC3339)}
	var err error
	if doc.Satellites, err = s.Satellites(); err != nil {
		return doc, err
	}
	if doc.Repeaters, err = s.Repeaters(); err != nil {
		return doc, err
	}
	if doc.Simplex, err = s.SimplexChannels(); err != nil {
		return doc, err
	}
	if doc.Settings, err = s.Settings(); err != nil {
		return doc, err
	}
	if doc.TLEs, err = s.TLEs(); err != nil {
		return doc, err
	}
	return doc, nil
}

// ExportYAML writes everything as YAML.
func (s *Store) ExportYAML() ([]byte, error) {
	doc, err := s.Snapshot()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("# radio-ctl data export — satellites, repeaters, simplex channels, settings, orbital elements.\n")
	buf.WriteString("# Import with: curl -X POST --data-binary @file.yaml 'http://HOST:8080/api/v1/import?mode=merge'\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

// ImportMode selects how Import treats existing data.
type ImportMode string

const (
	// ImportMerge updates entries with the same name and adds new ones.
	ImportMerge ImportMode = "merge"
	// ImportReplace deletes all satellites, repeaters and simplex channels
	// first (settings are merged).
	ImportReplace ImportMode = "replace"
)

// ImportResult counts what an import did.
type ImportResult struct {
	Mode       ImportMode `json:"mode"`
	Satellites Counts     `json:"satellites"`
	Repeaters  Counts     `json:"repeaters"`
	Simplex    Counts     `json:"simplex"`
	Settings   int        `json:"settings"`
	TLEs       int        `json:"tles"`
}

// Counts of created and updated entries.
type Counts struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
}

// ParseDocument decodes a YAML (or JSON) document and validates every entry.
// Errors name the offending entry.
func ParseDocument(data []byte) (Document, error) {
	var doc Document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return doc, invalid("invalid document: %v", err)
	}
	if doc.Version == 0 {
		doc.Version = ExportVersion
	}
	if doc.Version > ExportVersion {
		return doc, invalid("document version %d is newer than this radio-ctl supports (%d)", doc.Version, ExportVersion)
	}
	names := map[string]bool{}
	for i := range doc.Satellites {
		if err := doc.Satellites[i].Normalize(); err != nil {
			return doc, invalid("satellites[%d] %q: %s", i, doc.Satellites[i].Name, err)
		}
		if names["sat:"+doc.Satellites[i].Name] {
			return doc, invalid("satellite %q appears twice", doc.Satellites[i].Name)
		}
		names["sat:"+doc.Satellites[i].Name] = true
	}
	for i := range doc.Repeaters {
		if err := doc.Repeaters[i].Normalize(); err != nil {
			return doc, invalid("repeaters[%d] %q: %s", i, doc.Repeaters[i].Name, err)
		}
		if names["rpt:"+doc.Repeaters[i].Name] {
			return doc, invalid("repeater %q appears twice", doc.Repeaters[i].Name)
		}
		names["rpt:"+doc.Repeaters[i].Name] = true
	}
	for i := range doc.Simplex {
		if err := doc.Simplex[i].Normalize(); err != nil {
			return doc, invalid("simplex[%d] %q: %s", i, doc.Simplex[i].Name, err)
		}
		if names["smx:"+doc.Simplex[i].Name] {
			return doc, invalid("simplex channel %q appears twice", doc.Simplex[i].Name)
		}
		names["smx:"+doc.Simplex[i].Name] = true
	}
	for i := range doc.TLEs {
		t := &doc.TLEs[i]
		sat, err := orbit.Parse(t.Name, t.Line1, t.Line2)
		if errors.Is(err, orbit.ErrDeepSpace) {
			continue
		}
		if err != nil {
			return doc, invalid("tles[%d] %q: %s", i, t.Name, err)
		}
		t.NoradID, t.Line1, t.Line2, t.Epoch = sat.NoradID, sat.Line1, sat.Line2, sat.Epoch
		if t.Source == "" {
			t.Source = "import"
		}
	}
	return doc, nil
}

// Import applies a document in one transaction: either everything is
// imported or nothing changes.
func (s *Store) Import(data []byte, mode ImportMode) (ImportResult, error) {
	res := ImportResult{Mode: mode}
	if mode != ImportMerge && mode != ImportReplace {
		return res, invalid(`mode must be "merge" or "replace"`)
	}
	doc, err := ParseDocument(data)
	if err != nil {
		return res, err
	}
	err = s.tx(func(q querier) error {
		ctx := context.Background()
		if mode == ImportReplace {
			for _, t := range []string{"transponders", "satellites", "repeaters", "simplex"} {
				if _, err := q.ExecContext(ctx, `DELETE FROM `+t); err != nil {
					return err
				}
			}
		}
		for _, sat := range doc.Satellites {
			var id int64
			err := q.QueryRowContext(ctx, `SELECT id FROM satellites WHERE name=?`, sat.Name).Scan(&id)
			if err == nil {
				if err := updateSatellite(q, id, sat); err != nil {
					return fmt.Errorf("satellite %q: %w", sat.Name, err)
				}
				res.Satellites.Updated++
				continue
			}
			if _, err := createSatellite(q, sat); err != nil {
				return fmt.Errorf("satellite %q: %w", sat.Name, err)
			}
			res.Satellites.Created++
		}
		for _, r := range doc.Repeaters {
			var id int64
			if err := q.QueryRowContext(ctx, `SELECT id FROM repeaters WHERE name=?`, r.Name).Scan(&id); err == nil {
				if err := updateRepeater(q, id, r); err != nil {
					return fmt.Errorf("repeater %q: %w", r.Name, err)
				}
				res.Repeaters.Updated++
				continue
			}
			if _, err := createRepeater(q, r); err != nil {
				return fmt.Errorf("repeater %q: %w", r.Name, err)
			}
			res.Repeaters.Created++
		}
		for _, x := range doc.Simplex {
			var id int64
			if err := q.QueryRowContext(ctx, `SELECT id FROM simplex WHERE name=?`, x.Name).Scan(&id); err == nil {
				if err := updateSimplex(q, id, x); err != nil {
					return fmt.Errorf("simplex %q: %w", x.Name, err)
				}
				res.Simplex.Updated++
				continue
			}
			if _, err := createSimplex(q, x); err != nil {
				return fmt.Errorf("simplex %q: %w", x.Name, err)
			}
			res.Simplex.Created++
		}
		res.Settings = len(doc.Settings)
		for _, t := range doc.TLEs {
			if _, err := q.ExecContext(ctx, `INSERT INTO tles (norad_id, name, line1, line2, epoch, source, fetched_at)
				VALUES (?,?,?,?,?,?,?) ON CONFLICT(norad_id) DO UPDATE SET name=excluded.name, line1=excluded.line1,
				line2=excluded.line2, epoch=excluded.epoch, source=excluded.source, fetched_at=excluded.fetched_at
				WHERE excluded.epoch >= tles.epoch`, t.NoradID, t.Name, t.Line1, t.Line2,
				t.Epoch.UTC().Format(time.RFC3339Nano), t.Source, t.FetchedAt.UTC().Format(time.RFC3339)); err != nil {
				return fmt.Errorf("tle %d: %w", t.NoradID, err)
			}
			res.TLEs++
		}
		return putSettings(q, doc.Settings)
	})
	var ve *ValidationError
	if err != nil && !errors.As(err, &ve) {
		return ImportResult{Mode: mode}, fmt.Errorf("import failed, nothing changed: %w", err)
	}
	return res, err
}

func yamlMarshal(v any) ([]byte, error) { return yaml.Marshal(v) }
