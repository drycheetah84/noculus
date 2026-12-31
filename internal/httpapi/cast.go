package httpapi

import (
	_ "embed"
	"net/http"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Casting to a browser. The headset creates a link with a PIN
// (xoc_create_cast_link) and posts a WebRTC offer
// (viewer_set_cast_session_handshake); the page answers it and the headset
// reads the answer back. Video flows directly between the two.

//go:embed cast.html
var castPage string

func (s *Server) handleCastPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.RecordByID(r.Context(), "cast_link", r.PathValue("id")); err != nil {
		http.Error(w, "This cast link has expired.", http.StatusNotFound)
		return
	}
	nonce := strings.TrimPrefix(requestID(), "req-")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; connect-src 'self'; media-src blob: 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'")
	_, _ = w.Write([]byte(strings.ReplaceAll(castPage, "{{NONCE}}", nonce)))
}

type castRequest struct {
	PIN         string `json:"pin"`
	HandshakeID string `json:"handshake_id"`
	Answer      string `json:"answer"`
}

// castHandshake checks the PIN and returns the headset's current offer.
func (s *Server) castHandshake(w http.ResponseWriter, r *http.Request) (req castRequest, h store.Record, ok bool) {
	if err := decodeJSONBody(r, &req, 256<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return req, h, false
	}
	ctx, id := r.Context(), r.PathValue("id")
	link, err := s.Store.RecordByID(ctx, "cast_link", id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "this cast link has expired", "NotFound", 404)
		return req, h, false
	}
	if !s.pins.Allow("cast:" + id) {
		writeAPIError(w, http.StatusTooManyRequests, "too many wrong PINs; create a new link", "TooManyRequests", 429)
		return req, h, false
	}
	if !equalText(asStringAny(link.Data["pin"]), strings.ToUpper(strings.TrimSpace(req.PIN))) {
		s.pins.Fail("cast:" + id)
		writeAPIError(w, http.StatusForbidden, "wrong PIN", "Forbidden", 403)
		return req, h, false
	}
	hs, err := s.Store.Records(ctx, "cast_handshake", link.UserID, "", 20)
	if err != nil {
		s.fail(w, r, err)
		return req, h, false
	}
	for _, c := range hs {
		if asStringAny(c.Data["offer"]) != "" && (link.Subject == "" || c.Subject == "" || c.Subject == link.Subject) {
			return req, c, true
		}
	}
	return req, h, true
}

func (s *Server) handleCastOffer(w http.ResponseWriter, r *http.Request) {
	if _, h, ok := s.castHandshake(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"handshake_id": h.ID, "offer": asStringAny(h.Data["offer"])})
	}
}

func (s *Server) handleCastAnswer(w http.ResponseWriter, r *http.Request) {
	req, h, ok := s.castHandshake(w, r)
	if !ok {
		return
	}
	if h.ID == "" || h.ID != req.HandshakeID || req.Answer == "" {
		writeAPIError(w, http.StatusConflict, "the headset started a new session; reload", "Conflict", 409)
		return
	}
	if asStringAny(h.Data["answer"]) != "" {
		writeAPIError(w, http.StatusConflict, "someone is already watching this session", "Conflict", 409)
		return
	}
	h.Data["answer"] = req.Answer
	if _, err := s.Store.PutRecord(r.Context(), h, 10*time.Minute); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
