package apksig

import (
	"bytes"
	"os"
	"testing"
)

// The files are one tiny app signed by apksigner with the same first key; the
// hash is keytool's.
func TestHash(t *testing.T) {
	for _, name := range []string{"v1", "v2", "v3", "rotated"} {
		b, err := os.ReadFile("testdata/" + name + ".apk")
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Hash(bytes.NewReader(b), int64(len(b))); err != nil || got != "gjKQtZV4MBfyOTCDnXZSsptRVxQ" {
			t.Errorf("%s: %q %v", name, got, err)
		}
		for n := 0; n < len(b); n += 97 { // cut files must not crash
			_, _ = Hash(bytes.NewReader(b[n:]), int64(len(b)-n))
			_, _ = Hash(bytes.NewReader(b[:n]), int64(n))
		}
	}
}
