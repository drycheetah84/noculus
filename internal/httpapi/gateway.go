package httpapi

import (
	"io"
	"net/http"
	"strings"
	"time"
)

// The headset's Presence service keeps a live connection to
// gateway.facebook.com for online status, parties and calls. Headsets flashed
// with --presence open it to this server instead. Nothing answers it yet: this
// writes down what the service asks, for whoever has a bridge open in the same
// network, to find out how to.

func (s *Server) gatewayRoutes(mux *http.ServeMux) {
	seen := map[string]bool{}
	for _, names := range patchLists(s.Cfg.PatchBundles) {
		for _, host := range names {
			host, _, _ := strings.Cut(host, ":") // a port may follow
			if !seen[host] {
				seen[host] = true
				mux.HandleFunc(host+"/", s.handleGateway)
			}
		}
	}
}

func (s *Server) handleGateway(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/readyz" {
		s.handleReady(w, r)
		return
	}
	if r.Method == http.MethodHead && r.URL.Path == "/" {
		return // the service only sends its requests once this works
	}
	if ip := clientIP(r); s.bridges.near(ip) || s.chatNotes.anybody() {
		// The connection stays open, so take what comes at first. The sign-in is
		// part of it.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<10))
		if !s.bridges.near(ip) {
			ip = s.chatNotes.friend(s, r, body)
		}
		if ip != "" {
			s.chatNotes.addFor(ip, r, s.requestToken(r), body)
		} else {
			s.chatNotes.outline(r, len(body))
		}
	}
	w.Header().Set("Connection", "close")
	writeAPIError(w, http.StatusServiceUnavailable, "not available yet", "Unavailable", 2)
}

// hideTokens blanks everything that looks like a sign-in of this server.
func hideTokens(s string) string {
	for from := 0; ; {
		i := strings.Index(s[from:], "omu_")
		if i < 0 {
			return s
		}
		i += from + 4
		end := i
		for end < len(s) && (s[end] == '-' || s[end] == '_' || s[end] >= '0' && s[end] <= '9' || s[end] >= 'a' && s[end] <= 'z' || s[end] >= 'A' && s[end] <= 'Z') {
			end++
		}
		s, from = s[:i]+s[end:], i
	}
}
