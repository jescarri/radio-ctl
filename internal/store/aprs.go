package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// APRS station database, position history and messages (ADR-0001 §5).

// Station is one APRS station, object or item as last heard.
type APRSStation struct {
	Call       string          `json:"call"`
	LastHeard  time.Time       `json:"last_heard"`
	FirstHeard time.Time       `json:"first_heard"`
	Packets    int             `json:"packets"`
	Channel    int             `json:"channel"`        // 0 = MAIN, 1 = SUB
	Via        string          `json:"via,omitempty"`  // the digipeater that delivered the last packet, "" = direct
	Path       string          `json:"path,omitempty"` // last path, as heard
	Type       string          `json:"type"`           // aprs packet type of the last packet
	Lat        *float64        `json:"lat,omitempty"`
	Lon        *float64        `json:"lon,omitempty"`
	PosTime    time.Time       `json:"pos_time,omitzero"`
	Symbol     string          `json:"symbol,omitempty"` // table + code, e.g. "/>"
	Course     *int            `json:"course,omitempty"`
	SpeedKmh   *float64        `json:"speed_kmh,omitempty"`
	AltitudeM  *float64        `json:"altitude_m,omitempty"`
	Comment    string          `json:"comment,omitempty"`
	Status     string          `json:"status,omitempty"`
	Weather    json.RawMessage `json:"weather,omitempty"`
	Owner      string          `json:"owner,omitempty"` // objects/items: the station that sent it
	Killed     bool            `json:"killed,omitempty"`
	LastRaw    string          `json:"last_raw,omitempty"`
}

// APRSPosition is one point of a station's track.
type APRSPosition struct {
	T         time.Time `json:"t"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Course    *int      `json:"course,omitempty"`
	SpeedKmh  *float64  `json:"speed_kmh,omitempty"`
	AltitudeM *float64  `json:"altitude_m,omitempty"`
}

const tfmt = time.RFC3339Nano

func ts(t time.Time) string { return t.UTC().Format(tfmt) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(tfmt, s)
	return t
}

const stationCols = `call, last_heard, first_heard, packets, channel, via, path, type, lat, lon, pos_time, symbol,
	course, speed_kmh, altitude_m, comment, status, weather, owner, killed, last_raw`

func scanStation(sc interface{ Scan(...any) error }) (APRSStation, error) {
	var st APRSStation
	var last, first, pt, weather string
	var lat, lon, spd, alt sql.NullFloat64
	var crs sql.NullInt64
	err := sc.Scan(&st.Call, &last, &first, &st.Packets, &st.Channel, &st.Via, &st.Path, &st.Type, &lat, &lon, &pt,
		&st.Symbol, &crs, &spd, &alt, &st.Comment, &st.Status, &weather, &st.Owner, &st.Killed, &st.LastRaw)
	if err != nil {
		return st, err
	}
	st.LastHeard, st.FirstHeard, st.PosTime = parseTS(last), parseTS(first), parseTS(pt)
	if lat.Valid && lon.Valid {
		st.Lat, st.Lon = &lat.Float64, &lon.Float64
	}
	if crs.Valid {
		c := int(crs.Int64)
		st.Course = &c
	}
	if spd.Valid {
		st.SpeedKmh = &spd.Float64
	}
	if alt.Valid {
		st.AltitudeM = &alt.Float64
	}
	if weather != "" {
		st.Weather = json.RawMessage(weather)
	}
	return st, nil
}

// APRSHeard is one decoded packet's contribution to the station database.
type APRSHeard struct {
	Call    string
	T       time.Time
	Channel int
	Via     string
	Path    string
	Type    string
	Raw     string
	// Optional fields: only set ones overwrite what is stored.
	Lat, Lon  *float64
	Symbol    string
	Course    *int
	SpeedKmh  *float64
	AltitudeM *float64
	Comment   *string
	Status    *string
	Weather   any
	Owner     string
	Killed    bool
}

// RecordAPRS merges a heard packet into the station database and, when it
// carries a position, appends it to the track. It returns the station.
func (s *Store) RecordAPRS(h APRSHeard) (APRSStation, error) {
	var out APRSStation
	err := s.tx(func(q querier) error {
		ctx := context.Background()
		row := q.QueryRowContext(ctx, `SELECT `+stationCols+` FROM aprs_stations WHERE call=?`, h.Call)
		st, err := scanStation(row)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			st = APRSStation{Call: h.Call, FirstHeard: h.T}
		case err != nil:
			return err
		}
		st.LastHeard, st.Channel, st.Via, st.Path, st.Type, st.LastRaw = h.T, h.Channel, h.Via, h.Path, h.Type, h.Raw
		st.Packets++
		st.Owner, st.Killed = h.Owner, h.Killed
		if h.Lat != nil && h.Lon != nil {
			st.Lat, st.Lon, st.PosTime = h.Lat, h.Lon, h.T
			st.Course, st.SpeedKmh = h.Course, h.SpeedKmh
			if h.AltitudeM != nil {
				st.AltitudeM = h.AltitudeM
			}
		}
		if h.Symbol != "" {
			st.Symbol = h.Symbol
		}
		if h.Comment != nil {
			st.Comment = *h.Comment
		}
		if h.Status != nil {
			st.Status = *h.Status
		}
		weather := string(st.Weather)
		if h.Weather != nil {
			b, _ := json.Marshal(h.Weather)
			weather = string(b)
			st.Weather = b
		}
		var crs any
		if st.Course != nil {
			crs = *st.Course
		}
		_, err = q.ExecContext(ctx, `INSERT INTO aprs_stations (`+stationCols+`)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(call) DO UPDATE SET last_heard=excluded.last_heard, packets=excluded.packets,
			channel=excluded.channel, via=excluded.via, path=excluded.path, type=excluded.type, lat=excluded.lat,
			lon=excluded.lon, pos_time=excluded.pos_time, symbol=excluded.symbol, course=excluded.course,
			speed_kmh=excluded.speed_kmh, altitude_m=excluded.altitude_m, comment=excluded.comment,
			status=excluded.status, weather=excluded.weather, owner=excluded.owner, killed=excluded.killed,
			last_raw=excluded.last_raw`,
			st.Call, ts(st.LastHeard), ts(st.FirstHeard), st.Packets, st.Channel, st.Via, st.Path, st.Type,
			nullF(st.Lat), nullF(st.Lon), tsOrEmpty(st.PosTime), st.Symbol, crs, nullF(st.SpeedKmh), nullF(st.AltitudeM),
			st.Comment, st.Status, weather, st.Owner, st.Killed, st.LastRaw)
		if err != nil {
			return err
		}
		if h.Lat != nil && h.Lon != nil {
			var c any
			if h.Course != nil {
				c = *h.Course
			}
			if _, err := q.ExecContext(ctx, `INSERT INTO aprs_positions (call, t, lat, lon, course, speed_kmh, altitude_m)
				VALUES (?,?,?,?,?,?,?)`, h.Call, ts(h.T), *h.Lat, *h.Lon, c, nullF(h.SpeedKmh), nullF(h.AltitudeM)); err != nil {
				return err
			}
		}
		out = st
		return nil
	})
	return out, err
}

func nullF(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func tsOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// APRSStations lists stations heard since since (zero = all), newest first.
func (s *Store) APRSStations(since time.Time, limit int) ([]APRSStation, error) {
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	rows, err := s.db.Query(`SELECT `+stationCols+` FROM aprs_stations WHERE last_heard >= ? ORDER BY last_heard DESC LIMIT ?`,
		tsOrEmpty(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APRSStation{}
	for rows.Next() {
		st, err := scanStation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// APRSStation returns one station.
func (s *Store) APRSStation(call string) (APRSStation, error) {
	st, err := scanStation(s.db.QueryRow(`SELECT `+stationCols+` FROM aprs_stations WHERE call=?`, strings.ToUpper(call)))
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// APRSTrack returns a station's positions since since, oldest first.
func (s *Store) APRSTrack(call string, since time.Time) ([]APRSPosition, error) {
	rows, err := s.db.Query(`SELECT t, lat, lon, course, speed_kmh, altitude_m FROM aprs_positions
		WHERE call=? AND t >= ? ORDER BY t LIMIT 5000`, strings.ToUpper(call), tsOrEmpty(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APRSPosition{}
	for rows.Next() {
		var p APRSPosition
		var t string
		var crs sql.NullInt64
		var spd, alt sql.NullFloat64
		if err := rows.Scan(&t, &p.Lat, &p.Lon, &crs, &spd, &alt); err != nil {
			return nil, err
		}
		p.T = parseTS(t)
		if crs.Valid {
			c := int(crs.Int64)
			p.Course = &c
		}
		if spd.Valid {
			p.SpeedKmh = &spd.Float64
		}
		if alt.Valid {
			p.AltitudeM = &alt.Float64
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PruneAPRS drops track points older than trackTTL and stations not heard
// for stationTTL.
func (s *Store) PruneAPRS(trackTTL, stationTTL time.Duration) error {
	now := time.Now()
	if _, err := s.db.Exec(`DELETE FROM aprs_positions WHERE t < ?`, ts(now.Add(-trackTTL))); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM aprs_stations WHERE last_heard < ?`, ts(now.Add(-stationTTL)))
	return err
}

// --- messages ------------------------------------------------------------------------------

// Message states.
const (
	MsgQueued   = "queued"   // outbound, not sent yet
	MsgSent     = "sent"     // outbound, sent at least once, waiting for an ack
	MsgAcked    = "acked"    // outbound, acknowledged
	MsgRejected = "rejected" // outbound, rejected by the recipient
	MsgFailed   = "failed"   // outbound, no ack after every retry
	MsgReceived = "received" // inbound
)

// APRSMessage is one message, either direction.
type APRSMessage struct {
	ID        int64     `json:"id"`
	T         time.Time `json:"t"`
	Direction string    `json:"direction"` // in | out
	Src       string    `json:"src"`
	Dst       string    `json:"dst"`
	Text      string    `json:"text"`
	MsgID     string    `json:"msgid,omitempty"`
	Kind      string    `json:"kind"` // message | bulletin | announcement
	State     string    `json:"state"`
	Tries     int       `json:"tries"`
	NextTry   time.Time `json:"next_try,omitzero"`
	Updated   time.Time `json:"updated"`
	Channel   int       `json:"channel"`
	Reason    string    `json:"reason,omitempty"`
}

const msgCols = `id, t, direction, src, dst, text, msgid, kind, state, tries, next_try, updated, channel, reason`

func scanMsg(sc interface{ Scan(...any) error }) (APRSMessage, error) {
	var m APRSMessage
	var t, nt, up string
	err := sc.Scan(&m.ID, &t, &m.Direction, &m.Src, &m.Dst, &m.Text, &m.MsgID, &m.Kind, &m.State, &m.Tries, &nt, &up, &m.Channel, &m.Reason)
	m.T, m.NextTry, m.Updated = parseTS(t), parseTS(nt), parseTS(up)
	return m, err
}

// AddAPRSMessage stores m and returns it with its ID.
func (s *Store) AddAPRSMessage(m APRSMessage) (APRSMessage, error) {
	if m.Updated.IsZero() {
		m.Updated = m.T
	}
	res, err := s.db.Exec(`INSERT INTO aprs_messages (t, direction, src, dst, text, msgid, kind, state, tries, next_try, updated, channel, reason)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, ts(m.T), m.Direction, m.Src, m.Dst, m.Text, m.MsgID, m.Kind, m.State, m.Tries,
		tsOrEmpty(m.NextTry), ts(m.Updated), m.Channel, m.Reason)
	if err != nil {
		return m, err
	}
	m.ID, _ = res.LastInsertId()
	return m, nil
}

// UpdateAPRSMessage writes the mutable fields (state, tries, next try, msgid, reason).
func (s *Store) UpdateAPRSMessage(m APRSMessage) error {
	_, err := s.db.Exec(`UPDATE aprs_messages SET state=?, tries=?, next_try=?, updated=?, msgid=?, reason=? WHERE id=?`,
		m.State, m.Tries, tsOrEmpty(m.NextTry), ts(m.Updated), m.MsgID, m.Reason, m.ID)
	return err
}

// APRSMessages lists messages, oldest first. peer filters a conversation
// (either direction); states filters by state.
func (s *Store) APRSMessages(peer string, since time.Time, states ...string) ([]APRSMessage, error) {
	q := `SELECT ` + msgCols + ` FROM aprs_messages WHERE t >= ?`
	args := []any{tsOrEmpty(since)}
	if peer != "" {
		q += ` AND (src = ? OR dst = ?)`
		args = append(args, strings.ToUpper(peer), strings.ToUpper(peer))
	}
	if len(states) > 0 {
		q += ` AND state IN (?` + strings.Repeat(",?", len(states)-1) + `)`
		for _, st := range states {
			args = append(args, st)
		}
	}
	q += ` ORDER BY t, id LIMIT 5000`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APRSMessage{}
	for rows.Next() {
		m, err := scanMsg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// APRSMessageByID returns one message.
func (s *Store) APRSMessageByID(id int64) (APRSMessage, error) {
	m, err := scanMsg(s.db.QueryRow(`SELECT `+msgCols+` FROM aprs_messages WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// FindInboundAPRSMessage finds a received message from src with msgid since
// since (duplicate detection: senders retry until they hear our ack).
func (s *Store) FindInboundAPRSMessage(src, msgid string, since time.Time) (APRSMessage, bool, error) {
	m, err := scanMsg(s.db.QueryRow(`SELECT `+msgCols+` FROM aprs_messages WHERE direction='in' AND src=? AND msgid=? AND t >= ?
		ORDER BY t DESC LIMIT 1`, src, msgid, ts(since)))
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

// NextAPRSMsgID returns a fresh outbound message number (1–99999, cycling).
func (s *Store) NextAPRSMsgID() (string, error) {
	var n sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(id) FROM aprs_messages WHERE direction='out'`).Scan(&n); err != nil {
		return "", err
	}
	return strconv.Itoa(int(n.Int64%99999) + 1), nil
}
