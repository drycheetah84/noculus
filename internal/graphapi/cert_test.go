package graphapi

import (
	"os"
	"testing"

	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/store"
)

// The installer compares this with the downloaded file and refuses a mismatch.
func TestBuildHasCertificateHash(t *testing.T) {
	w := newWorld(t)
	f, err := os.Open("../apksig/testdata/v2.apk")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sha, _, rel, err := w.s.Blob.Save(f)
	if err != nil {
		t.Fatal(err)
	}
	x := w.as(w.a, nil)
	for range 2 { // read, then remembered
		get, _ := x.binaryFull(w.app, store.Binary{ID: "b", SHA256: sha, BlobPath: rel})["apk_cert_signature"].(func() any)
		if get == nil || get() != "gjKQtZV4MBfyOTCDnXZSsptRVxQ" {
			t.Fatal("wrong certificate hash")
		}
	}
	if x.s.certHash(store.Binary{SHA256: "none", BlobPath: "missing"}) != "" {
		t.Fatal("hash of a missing file")
	}
}

func testBlobs(t *testing.T) *blob.Store {
	t.Helper()
	b, err := blob.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}
