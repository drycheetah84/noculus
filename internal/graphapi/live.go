package graphapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// ErrNotLive is for operations that can't run over and over.
var ErrNotLive = errors.New("not a live query")

// Live answers an operation for a live connection, in the same words as for a
// request by HTTP. It is called again whenever something may have changed, so
// it refuses operations that change something. Fixed answers need no second
// call.
func (s *Service) Live(ctx context.Context, token, docID, name string, vars json.RawMessage) (answer []byte, fixed bool, err error) {
	known := s.byDocID[docID]
	if doc, ok := relay.Ops[docID]; ok {
		known = doc.Name
	}
	if known != "" {
		name = known
	} else if _, ok := s.byName[name]; !ok {
		return nil, false, ErrNotLive
	}
	if !strings.HasSuffix(name, "LiveQuery") && !strings.HasSuffix(name, "Subscription") {
		return nil, false, ErrNotLive
	}
	if len(vars) == 0 {
		vars = json.RawMessage("{}")
	}
	body, err := json.Marshal(map[string]any{"doc_id": docID, "fb_api_req_friendly_name": name, "variables": vars})
	if err != nil {
		return nil, false, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/graphql", bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-FB-App-Hint", "live")
	w := &liveWriter{h: http.Header{}}
	s.ServeHTTP(w, r)
	fixed = w.h.Get("X-Private-GraphQL-Unimplemented") != "" || w.h.Get("X-Private-GraphQL-Unknown") != ""
	return bytes.TrimSpace(w.b.Bytes()), fixed, ctx.Err()
}

type liveWriter struct {
	h http.Header
	b bytes.Buffer
}

func (w *liveWriter) Header() http.Header         { return w.h }
func (w *liveWriter) Write(b []byte) (int, error) { return w.b.Write(b) }
func (w *liveWriter) WriteHeader(int)             {}

// UserOf is whose token it is. A headset's own token stands for its owner.
func (s *Service) UserOf(ctx context.Context, token string) (store.User, error) {
	p := PrincipalFrom(s.withToken(ctx, token))
	if p == nil || p.User == nil {
		return store.User{}, auth.ErrUnauthorized
	}
	return *p.User, nil
}
