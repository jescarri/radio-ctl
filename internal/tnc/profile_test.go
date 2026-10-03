package tnc

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Direwolf must never be able to key anything: radio-ctl's arbiter is the
// only TX authority (never-PTT-live; a Hamlib PTT line once reached a live
// daemon on localhost:4532).
func TestRenderHasNoPTT(t *testing.T) {
	ptt := regexp.MustCompile(`(?mi)^\s*PTT\b`)
	for _, p := range Profiles {
		conf, err := Render(p, ConfParams{Callsign: "XE1ABC", UDPPort: 7355, TXDevice: fifoDevice, AGWPort: 8000})
		if err != nil {
			t.Fatal(err)
		}
		if ptt.MatchString(conf) {
			t.Fatalf("%s: PTT line in\n%s", p.Name, conf)
		}
		for _, want := range []string{"ADEVICE UDP:7355 file:FILE=tx.fifo", "ACHANNELS 2", "MYCALL XE1ABC", "AGWPORT 8000", "KISSPORT 0"} {
			if !strings.Contains(conf, want) {
				t.Errorf("%s: missing %q", p.Name, want)
			}
		}
	}
	sat, _ := ProfileByName("sat-1200")
	conf, _ := Render(sat, ConfParams{UDPPort: 1, AGWPort: 2})
	if !strings.Contains(conf, "TXDELAY 40") || !strings.Contains(conf, "MYCALL N0CALL") {
		t.Fatalf("sat profile:\n%s", conf)
	}
}

func TestProfileValidation(t *testing.T) {
	p, _ := ProfileByName("aprs-1200")
	p.Channels[0].Modem = 9600
	if p.Validate() == nil {
		t.Fatal("9600 accepted")
	}
	p, _ = ProfileByName("aprs-1200")
	p.Path = []string{"bad call!"}
	if p.Validate() == nil {
		t.Fatal("bad path accepted")
	}
	p, _ = ProfileByName("aprs-1200")
	p.FX25 = 7
	if p.Validate() == nil {
		t.Fatal("fx25 7 accepted")
	}
}

func TestLevelParser(t *testing.T) {
	var lp levelParser
	for _, l := range []string{
		"W1AW audio level = 50(14/14)    _||||||__",
		"[0.3] W1AW>APDW17,WIDE2-1:=4903.50N/07201.75W-Test",
		"VE7XYZ-9 audio level = 31(9/12)    _||||_|__",
		"[1.3] VE7XYZ-9>S32U6T:`(_fn",
	} {
		lp.line(l, time.Now())
	}
	if lp.levels[0].Level != 50 || lp.levels[0].From != "W1AW" || lp.levels[1].Level != 31 || lp.levels[1].Space != 12 {
		t.Fatalf("%+v", lp.levels)
	}
	lp.line("ADEVICE0: Sample rate approx. 48.0 k, 0 errors, receive audio levels CH0 7, CH1 9", time.Now())
	if lp.levels[0].Level != 7 || lp.levels[1].Level != 9 {
		t.Fatalf("%+v", lp.levels)
	}
}

func TestMakeFIFOCreatesDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new", "tnc", FIFOName)
	if err := makeFIFO(p); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(p); err != nil { // idempotent
		t.Fatal(err)
	}
}
