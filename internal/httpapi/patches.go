package httpapi

import (
	_ "embed"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/quest-private/meta-backend/internal/patcher"
)

// metaEurekaKey is the public key that stock Quest 3 software trusts for
// device certificates (FRL_EUREKA_SERVER_KEY in DeviceAuthServer).
//
//go:embed meta_eureka.pub.pem
var metaEurekaKey string

// handlePatches tells noculus-patcher what to change so that a headset uses
// this server. META_PATCH_HOSTS lists the names, old=new, with commas;
// META_PATCH_STRINGS single strings of an app, App:old=new, and
// META_PATCH_BUNDLES names in an APEX that is only changed on request.
func (s *Server) handlePatches(w http.ResponseWriter, r *http.Request) {
	p := patcher.Patches{Format: patcher.PatchFormat, Hosts: map[string]string{}, Keys: map[string]string{metaEurekaKey: string(s.PKI.ServerPubPEM)}}
	for _, pair := range strings.Split(s.Cfg.PatchHosts, ",") {
		if from, to, ok := strings.Cut(strings.TrimSpace(pair), "="); ok {
			p.Hosts[from] = to
		}
	}
	p.Strings, p.Bundles = patchLists(s.Cfg.PatchStrings), patchLists(s.Cfg.PatchBundles)
	if err := p.Check(); err != nil {
		writeAPIError(w, http.StatusNotFound, err.Error(), "NotFound", 404)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, p)
}

func patchLists(text string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, one := range strings.Split(text, ",") {
		app, pair, _ := strings.Cut(strings.TrimSpace(one), ":")
		if from, to, ok := strings.Cut(pair, "="); ok {
			if out[app] == nil {
				out[app] = map[string]string{}
			}
			out[app][from] = to
		}
	}
	return out
}

var downloads = map[string]bool{
	"noculus-patcher-windows.exe": true, "noculus-patcher-mac-apple": true, "noculus-patcher-mac-intel": true,
	"noculus-patcher-linux": true, "noculus-patcher-linux-arm": true,
}

// handleDownload serves the tools that the deployment puts in DataDir/downloads.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !downloads[name] {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename="+name)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(s.Cfg.DataDir, "downloads", name))
}
