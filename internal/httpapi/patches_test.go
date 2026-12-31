package httpapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/quest-private/meta-backend/internal/patcher"
	"github.com/quest-private/meta-backend/internal/pki"
)

func TestPatches(t *testing.T) {
	w := newWorld(t)
	var err error
	w.s.PKI, err = pki.LoadOrCreate(t.TempDir())
	must(t, err)
	if r := w.call("GET", "/patches.json", "", nil); r.code != 404 {
		t.Fatalf("without names: %d", r.code)
	}
	w.s.Cfg.PatchHosts = "graph.oculus.com=gro.fluxless.net, meta.graph.meta.com=metagr.fluxless.net"
	w.s.Cfg.PatchStrings = "Metacam:facebook.com=fluxless.net"
	w.s.Cfg.PatchBundles = "com.meta.quest:gateway.facebook.com=gateway.fluxless.net"
	r := w.call("GET", "/patches.json", "", nil)
	var p patcher.Patches
	if err := json.Unmarshal(r.raw, &p); err != nil || r.code != 200 || p.Check() != nil || len(p.Hosts) != 2 || p.Strings["Metacam"]["facebook.com"] != "fluxless.net" || p.Bundles["com.meta.quest"]["gateway.facebook.com"] != "gateway.fluxless.net" || p.Keys[metaEurekaKey] != string(w.s.PKI.ServerPubPEM) {
		t.Fatalf("%d %s %v", r.code, r.raw, err)
	}
	w.s.Cfg.DataDir = t.TempDir()
	_ = os.Mkdir(filepath.Join(w.s.Cfg.DataDir, "downloads"), 0o755)
	_ = os.WriteFile(filepath.Join(w.s.Cfg.DataDir, "downloads", "noculus-patcher-linux"), []byte("tool"), 0o644)
	if r := w.call("GET", "/downloads/noculus-patcher-linux", "", nil); r.code != 200 || string(r.raw) != "tool" {
		t.Fatalf("download: %d %q", r.code, r.raw)
	}
	if r := w.call("GET", "/downloads/noculus.db", "", nil); r.code != 404 {
		t.Fatalf("another file: %d", r.code)
	}
}
