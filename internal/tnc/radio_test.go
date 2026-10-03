package tnc

import (
	"strings"
	"testing"
	"time"

	"gitlab.identitylabs.mx/ai/radio-ctl/internal/rig"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/store"
	"gitlab.identitylabs.mx/ai/radio-ctl/internal/transport"
)

// FakeRig only. Its start state is a repeater on MAIN (146.940 FM −600 kHz,
// tone): exactly what must not be used for APRS.
func newRadioSvc(t *testing.T, tracking *bool) (*Service, *rig.Rig) {
	t.Helper()
	f := transport.NewFakeRig()
	link := transport.NewFakeLink(f, transport.LinkConfig{Timeout: 300 * time.Millisecond})
	r, err := rig.New(rig.Config{Transport: link})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Open(false); err != nil {
		t.Fatal(err)
	}
	if err := r.Do(func(s *rig.Session) error { return s.RefreshAll() }); err != nil {
		t.Fatal(err)
	}
	st, _, _ := store.Open(":memory:")
	t.Cleanup(func() { r.Close(); st.Close() })
	svc := New(Config{Rig: r, Store: st, Dir: t.TempDir(), TrackerActive: func() bool { return tracking != nil && *tracking }})
	return svc, r
}

func TestRadioSetupForAPRS(t *testing.T) {
	svc, r := newRadioSvc(t, nil)
	// The IC-910 cannot report its duplex offset (0F read NAKs); once set
	// through radio-ctl it is known. Put the repeater setup on MAIN.
	if err := r.Do(func(s *rig.Session) error {
		if err := s.SetRptrShift(rig.VFOMain, rig.ShiftMinus); err != nil {
			return err
		}
		return s.SetFunc(rig.VFOMain, "TONE", true)
	}); err != nil {
		t.Fatal(err)
	}
	warn := strings.Join(svc.RadioCheck(), "\n")
	for _, want := range []string{"MAIN is on 146.9400 MHz, the profile uses 144.3900 MHz", "repeater offset (-)", "CTCSS tone"} {
		if !strings.Contains(warn, want) {
			t.Errorf("missing warning %q in\n%s", want, warn)
		}
	}
	if err := svc.Tune(); err != nil {
		t.Fatal(err)
	}
	if w := svc.RadioCheck(); len(w) != 0 {
		t.Fatalf("after tuning: %q", w)
	}
	m := r.Snapshot().Bands["Main"]
	if m.FreqHz != 144_390_000 || m.Mode != "FM" || m.ToneOn || m.Shift != "None" {
		t.Fatalf("MAIN %+v", m)
	}
	if r.Snapshot().Band != "Main" {
		t.Fatal("MAIN not selected")
	}
}

func TestFrequencyValidationAndSUB(t *testing.T) {
	svc, r := newRadioSvc(t, nil)
	if err := svc.SetFrequencies("aprs-1200", Frequencies{MainHz: 144_390_000, SubHz: 145_825_000}); err == nil {
		t.Fatal("MAIN and SUB on the same band accepted")
	}
	if err := svc.SetFrequencies("aprs-1200", Frequencies{MainHz: 50_000_000}); err == nil {
		t.Fatal("6 m accepted")
	}
	if err := svc.SetFrequencies("sat-1200", Frequencies{MainHz: 145_825_000}); err == nil {
		t.Fatal("frequencies on a satellite profile accepted")
	}
	if err := svc.SetFrequencies("packet-1200", Frequencies{MainHz: 145_010_000, SubHz: 433_500_000}); err != nil {
		t.Fatal(err)
	}
	if got := svc.Status().AllFreqs["packet-1200"]; got.MainHz != 145_010_000 || got.SubHz != 433_500_000 {
		t.Fatalf("stored %+v", got)
	}
	svc.mu.Lock()
	svc.profile, _ = ProfileByName("packet-1200")
	svc.mu.Unlock()
	if err := svc.Tune(); err != nil {
		t.Fatal(err)
	}
	if s := r.Snapshot().Bands["Sub"]; s.FreqHz != 433_500_000 || s.Mode != "FM" {
		t.Fatalf("SUB %+v", s)
	}
}

func TestTerrestrialProfileRefusedWhileTracking(t *testing.T) {
	tracking := true
	svc, _ := newRadioSvc(t, &tracking)
	svc.cfg.Hub = nil
	// Start needs the hub; check the rule through the satellite hint instead.
	svc.mu.Lock()
	svc.profile, _ = ProfileByName("sat-1200")
	svc.mu.Unlock()
	if w := svc.RadioCheck(); len(w) != 0 {
		t.Fatalf("sat profile while tracking: %q", w)
	}
	tracking = false
	if w := svc.RadioCheck(); len(w) != 1 || !strings.Contains(w[0], "Tracking page") {
		t.Fatalf("sat profile without tracking: %q", w)
	}
	if err := svc.Tune(); err == nil {
		t.Fatal("tuned a satellite profile")
	}
}
