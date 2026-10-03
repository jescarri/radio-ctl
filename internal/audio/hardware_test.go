//go:build hardware

package audio

import (
	"os"
	"testing"
)

// Capture-only check against a real card (never plays, never keys a radio):
//
//	RADIO_CTL_AUDIO_DEV=hw:CARD=CODEC go test -tags hardware -run Hardware ./internal/audio/
func TestHardwareCapture(t *testing.T) {
	dev := os.Getenv("RADIO_CTL_AUDIO_DEV")
	if dev == "" {
		t.Skip("RADIO_CTL_AUDIO_DEV not set")
	}
	for name, open := range map[string]func(string) (Source, error){"alsa": OpenALSACapture, "exec": OpenExecCapture} {
		src, err := open(dev)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		buf := make([]int16, BlockSamples)
		var m [2]meter
		for range 100 { // 1 s
			if err := src.Read(buf); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for i, s := range buf {
				m[i%2].add(s)
			}
		}
		src.Close()
		t.Logf("%s: MAIN %+v SUB %+v", name, m[0].take(), m[1].take())
	}
}
