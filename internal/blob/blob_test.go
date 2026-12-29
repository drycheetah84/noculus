package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

func TestSaveAndResolve(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("hello private meta backend\n")
	sha, size, rel, err := s.SaveBytes(payload)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(payload)
	if sha != hex.EncodeToString(want[:]) || size != int64(len(payload)) {
		t.Fatalf("sha=%s size=%d", sha, size)
	}
	f, _, err := s.Open(rel)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if string(got) != string(payload) {
		t.Fatalf("content mismatch")
	}
	// Saving identical bytes again is idempotent.
	sha2, _, rel2, err := s.SaveBytes(payload)
	if err != nil || sha2 != sha || rel2 != rel {
		t.Fatalf("idempotent save failed")
	}
	for _, bad := range []string{"../secret", "blobs/../../x", "/etc/passwd", ""} {
		if _, err := s.Resolve(bad); err == nil {
			t.Fatalf("expected traversal rejection for %q", bad)
		}
	}
	_ = strings.Builder{}
}
