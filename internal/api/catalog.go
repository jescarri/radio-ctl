package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/preset"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
)

// Catalog endpoints: satellites (with transponders), repeaters, simplex
// channels, settings, and YAML export/import. Changes are published as
// {"kind":"catalog","name":"satellite|repeater|simplex|settings","text":"created|updated|deleted|imported"}
// events so every open console refreshes.

func (s *Server) catalogRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/satellites", s.listSatellites)
	m.HandleFunc("POST /api/v1/satellites", s.createSatellite)
	m.HandleFunc("GET /api/v1/satellites/{id}", s.getSatelliteByID)
	m.HandleFunc("PUT /api/v1/satellites/{id}", s.updateSatellite)
	m.HandleFunc("DELETE /api/v1/satellites/{id}", s.deleteSatellite)
	m.HandleFunc("POST /api/v1/satellites/{id}/transponders", s.addTransponder)
	m.HandleFunc("PUT /api/v1/satellites/{id}/transponders/{tid}", s.updateTransponder)
	m.HandleFunc("DELETE /api/v1/satellites/{id}/transponders/{tid}", s.deleteTransponder)
	m.HandleFunc("POST /api/v1/satellites/{id}/transponders/{tid}/apply", s.applyTransponder)
	m.HandleFunc("POST /api/v1/satellites/{id}/transponders/{tid}/tune", s.tuneTransponder)

	m.HandleFunc("GET /api/v1/repeaters", s.listRepeaters)
	m.HandleFunc("GET /api/v1/repeaters/suggest", s.suggestRepeater)
	m.HandleFunc("POST /api/v1/repeaters", s.createRepeater)
	m.HandleFunc("GET /api/v1/repeaters/{id}", s.getRepeaterByID)
	m.HandleFunc("PUT /api/v1/repeaters/{id}", s.updateRepeater)
	m.HandleFunc("DELETE /api/v1/repeaters/{id}", s.deleteRepeater)
	m.HandleFunc("POST /api/v1/repeaters/{id}/apply", s.applyRepeater)

	m.HandleFunc("GET /api/v1/simplex", s.listSimplex)
	m.HandleFunc("POST /api/v1/simplex", s.createSimplex)
	m.HandleFunc("GET /api/v1/simplex/{id}", s.getSimplexByID)
	m.HandleFunc("PUT /api/v1/simplex/{id}", s.updateSimplex)
	m.HandleFunc("DELETE /api/v1/simplex/{id}", s.deleteSimplex)
	m.HandleFunc("POST /api/v1/simplex/{id}/apply", s.applySimplex)

	m.HandleFunc("GET /api/v1/settings", s.getSettings)
	m.HandleFunc("PUT /api/v1/settings", s.putSettings)
	m.HandleFunc("GET /api/v1/export", s.export)
	m.HandleFunc("POST /api/v1/import", s.importData)
}

// storeErr writes a store failure: validation 400, missing 404, else 500.
func storeErr(w http.ResponseWriter, err error) {
	var ve *store.ValidationError
	switch {
	case errors.As(err, &ve):
		badRequest(w, ve.Msg)
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found", Code: "ENOENT"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: err.Error(), Code: "EIO", Hamlib: -int(rig.EIO)})
	}
}

func (s *Server) changed(what, action string, id int64) {
	s.rig.Bus().Publish(rig.Event{Kind: rig.EventCatalog, Name: what, Text: action, Value: ptrF(float64(id))})
}

func ptrF(v float64) *float64 { return &v }

func idParam(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, name+" must be a positive integer")
		return 0, false
	}
	return id, true
}

// --- satellites ------------------------------------------------------------------

func (s *Server) listSatellites(w http.ResponseWriter, _ *http.Request) {
	sats, err := s.store.Satellites()
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, sats)
}

func (s *Server) createSatellite(w http.ResponseWriter, r *http.Request) {
	var sat store.Satellite
	if !decode(w, r, &sat) {
		return
	}
	sat.Source = store.SourceManual // SatNOGS entries come in through /catalog/{norad}/add
	sat, err := s.store.CreateSatellite(sat)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("satellite", "created", sat.ID)
	writeJSON(w, http.StatusCreated, sat)
}

func (s *Server) getSatelliteByID(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	sat, err := s.store.Satellite(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, sat)
}

func (s *Server) updateSatellite(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		store.Satellite
		Favorite *bool `json:"favorite"` // omitted: unchanged
	}
	if !decode(w, r, &body) {
		return
	}
	old, err := s.store.Satellite(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	sat := body.Satellite
	sat.Favorite = old.Favorite
	if body.Favorite != nil {
		sat.Favorite = *body.Favorite
	}
	// A hand edit takes a SatNOGS entry out of automatic updates.
	sat.Source = old.Source
	if old.Source == store.SourceSatnogs {
		sat.Source = store.SourceEdited
	}
	sat, err = s.store.UpdateSatellite(id, sat)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("satellite", "updated", id)
	writeJSON(w, 200, sat)
}

func (s *Server) deleteSatellite(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteSatellite(id); err != nil {
		storeErr(w, err)
		return
	}
	s.changed("satellite", "deleted", id)
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Server) addTransponder(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var t store.Transponder
	if !decode(w, r, &t) {
		return
	}
	sat, err := s.store.AddTransponder(id, t)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.store.MarkEdited(id); err == nil && sat.Source == store.SourceSatnogs {
		sat.Source = store.SourceEdited
	}
	s.changed("satellite", "updated", id)
	writeJSON(w, http.StatusCreated, sat)
}

func (s *Server) updateTransponder(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	tid, ok := idParam(w, r, "tid")
	if !ok {
		return
	}
	var t store.Transponder
	if !decode(w, r, &t) {
		return
	}
	sat, err := s.store.UpdateTransponder(id, tid, t)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.store.MarkEdited(id); err == nil && sat.Source == store.SourceSatnogs {
		sat.Source = store.SourceEdited
	}
	s.changed("satellite", "updated", id)
	writeJSON(w, 200, sat)
}

func (s *Server) deleteTransponder(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	tid, ok := idParam(w, r, "tid")
	if !ok {
		return
	}
	sat, err := s.store.DeleteTransponder(id, tid)
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.store.MarkEdited(id); err == nil && sat.Source == store.SourceSatnogs {
		sat.Source = store.SourceEdited
	}
	s.changed("satellite", "updated", id)
	writeJSON(w, 200, sat)
}

type tuneReq struct {
	DownlinkHz uint64 `json:"downlink_hz,omitempty"` // position in the passband; 0 = centre
}

// applyTransponder sets the radio up for a transponder: satellite mode on,
// uplink and downlink programmed (at downlink_hz within a linear passband,
// with the uplink following — inverted for inverting transponders).
func (s *Server) applyTransponder(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	tid, ok := idParam(w, r, "tid")
	if !ok {
		return
	}
	var req tuneReq
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	sat, tp, err := s.store.Transponder(id, tid)
	if err != nil {
		storeErr(w, err)
		return
	}
	p := store.TransponderPreset(sat, tp, req.DownlinkHz)
	s.applyAndWrite(w, p)
}

// --- repeaters ---------------------------------------------------------------------

func (s *Server) listRepeaters(w http.ResponseWriter, _ *http.Request) {
	rs, err := s.store.Repeaters()
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, rs)
}

// suggestRepeater proposes shift/offset for an output frequency (quick entry).
func (s *Server) suggestRepeater(w http.ResponseWriter, r *http.Request) {
	hz, err := strconv.ParseUint(r.URL.Query().Get("output_hz"), 10, 64)
	if err != nil || !rig.InRxRange(hz) {
		badRequest(w, "output_hz must be a frequency inside the IC-910 bands")
		return
	}
	shift, off := store.SuggestShift(hz)
	writeJSON(w, 200, map[string]any{"output_hz": hz, "shift": shift, "offset_hz": off,
		"note": "ITU Region 2 band plan suggestion; check your local repeater directory"})
}

func (s *Server) createRepeater(w http.ResponseWriter, r *http.Request) {
	var rp store.Repeater
	if !decode(w, r, &rp) {
		return
	}
	rp, err := s.store.CreateRepeater(rp)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("repeater", "created", rp.ID)
	writeJSON(w, http.StatusCreated, rp)
}

func (s *Server) getRepeaterByID(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	rp, err := s.store.Repeater(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, rp)
}

func (s *Server) updateRepeater(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var rp store.Repeater
	if !decode(w, r, &rp) {
		return
	}
	rp, err := s.store.UpdateRepeater(id, rp)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("repeater", "updated", id)
	writeJSON(w, 200, rp)
}

func (s *Server) deleteRepeater(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteRepeater(id); err != nil {
		storeErr(w, err)
		return
	}
	s.changed("repeater", "deleted", id)
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

type applyReq struct {
	// Memory, when 1-99, stores the result in that channel (overrides the
	// entry's own memory field; -1 = do not store).
	Memory *int `json:"memory_channel,omitempty"`
}

func (s *Server) applyRepeater(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var req applyReq
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	rp, err := s.store.Repeater(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	p := preset.Preset{Name: rp.Name, Kind: preset.KindRepeater, Repeater: &preset.Repeater{
		OutputHz: rp.OutputHz, Shift: rp.Shift, OffsetHz: rp.OffsetHz, ToneMode: rp.ToneMode, ToneHz: rp.ToneHz,
		Band: rp.Band, Narrow: rp.Narrow, Memory: memoryOverride(rp.Memory, req.Memory)}}
	s.applyAndWrite(w, p)
}

func memoryOverride(own int, req *int) int {
	if req == nil {
		return own
	}
	if *req < 0 {
		return 0
	}
	return *req
}

// --- simplex -----------------------------------------------------------------------------

func (s *Server) listSimplex(w http.ResponseWriter, _ *http.Request) {
	xs, err := s.store.SimplexChannels()
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, xs)
}

func (s *Server) createSimplex(w http.ResponseWriter, r *http.Request) {
	var x store.Simplex
	if !decode(w, r, &x) {
		return
	}
	x, err := s.store.CreateSimplex(x)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("simplex", "created", x.ID)
	writeJSON(w, http.StatusCreated, x)
}

func (s *Server) getSimplexByID(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	x, err := s.store.SimplexChannel(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, x)
}

func (s *Server) updateSimplex(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var x store.Simplex
	if !decode(w, r, &x) {
		return
	}
	x, err := s.store.UpdateSimplex(id, x)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("simplex", "updated", id)
	writeJSON(w, 200, x)
}

func (s *Server) deleteSimplex(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteSimplex(id); err != nil {
		storeErr(w, err)
		return
	}
	s.changed("simplex", "deleted", id)
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Server) applySimplex(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	var req applyReq
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	x, err := s.store.SimplexChannel(id)
	if err != nil {
		storeErr(w, err)
		return
	}
	p := preset.Preset{Name: x.Name, Kind: preset.KindSimplex, Simplex: &preset.Simplex{
		FreqHz: x.FreqHz, Mode: x.Mode, Band: x.Band, Memory: memoryOverride(x.Memory, req.Memory)}}
	s.applyAndWrite(w, p)
}

// --- settings / export / import -------------------------------------------------------

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) {
	v, err := s.store.Settings()
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// putSettings merges the body into the settings; null deletes a key.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var vals map[string]any
	if !decode(w, r, &vals) {
		return
	}
	v, err := s.store.PutSettings(vals)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("settings", "updated", 0)
	writeJSON(w, 200, v)
}

// export returns everything as YAML (?format=json for JSON).
func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("format") == "json" {
		doc, err := s.store.Snapshot()
		if err != nil {
			storeErr(w, err)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="radio-ctl-export.json"`)
		writeJSON(w, 200, doc)
		return
	}
	y, err := s.store.ExportYAML()
	if err != nil {
		storeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="radio-ctl-export.yaml"`)
	w.Write(y)
}

// importData applies a YAML or JSON document: ?mode=merge (default) updates
// entries with the same name and adds new ones; ?mode=replace swaps the
// satellites, repeaters and simplex channels for the document's. Either the
// whole document is imported or nothing changes.
func (s *Server) importData(w http.ResponseWriter, r *http.Request) {
	mode := store.ImportMode(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = store.ImportMerge
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		badRequest(w, "reading body: "+err.Error())
		return
	}
	res, err := s.store.Import(body, mode)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.changed("catalog", "imported", 0)
	writeJSON(w, 200, res)
}

// tuneTransponder moves within a transponder's passband: it sets only the
// downlink and the matching uplink frequency (no mode, tone or satellite-mode
// changes), so a UI slider or knob can call it continuously. Apply the
// transponder first to set the radio up.
func (s *Server) tuneTransponder(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r, "id")
	if !ok {
		return
	}
	tid, ok := idParam(w, r, "tid")
	if !ok {
		return
	}
	var req tuneReq
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	_, tp, err := s.store.Transponder(id, tid)
	if err != nil {
		storeErr(w, err)
		return
	}
	up, down := tp.Tune(req.DownlinkHz)
	upBand, downBand := rig.VFOSub, rig.VFOMain
	if tp.UplinkBand == "Main" {
		upBand, downBand = rig.VFOMain, rig.VFOSub
	}
	s.run(w, func(sess *rig.Session) (any, error) {
		if err := sess.SetFreq(downBand, down); err != nil {
			return nil, err
		}
		if up != 0 { // a beacon has no uplink
			if err := sess.SetFreq(upBand, up); err != nil {
				return nil, err
			}
		}
		return map[string]any{"uplink_hz": up, "downlink_hz": down, "uplink_band": upBand.String(), "downlink_band": downBand.String()}, nil
	})
}
