package graphapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/store"
)

type HandlerFunc func(ctx context.Context, s *Service, req *Request) (any, error)

type Service struct {
	Store         *store.Store
	Auth          *auth.Service
	PKI           *pki.Authority
	Blob          *blob.Store
	Log           *slog.Logger
	PublicBaseURL string

	handlers   map[string]HandlerFunc
	byName     map[string]OpMeta
	byDocID    map[string]string
	catalog    map[string]catalogOp
	seenOps    map[string]int64
	unknownOps atomic.Uint64
	implOps    atomic.Uint64
	fallbackOps atomic.Uint64
	totalOps   atomic.Uint64
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p *auth.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func PrincipalFrom(ctx context.Context) *auth.Principal {
	p, _ := ctx.Value(principalKey{}).(*auth.Principal)
	return p
}

func UserFrom(ctx context.Context) *store.User {
	if p := PrincipalFrom(ctx); p != nil {
		return p.User
	}
	return nil
}

func NewService(st *store.Store, ah *auth.Service, authority *pki.Authority, bl *blob.Store, log *slog.Logger, publicBaseURL string) *Service {
	s := &Service{
		Store: st, Auth: ah, PKI: authority, Blob: bl, Log: log, PublicBaseURL: strings.TrimRight(publicBaseURL, "/"),
		handlers: map[string]HandlerFunc{}, byName: map[string]OpMeta{}, byDocID: map[string]string{}, seenOps: map[string]int64{},
	}
	for _, ops := range [][]OpMeta{BuiltinOperations, AppSafetyOperations, OSUpdaterOperations, AuthOperations} {
		for _, op := range ops {
			s.byName[op.Name] = op
			if op.ClientDocID != "" {
				s.byDocID[op.ClientDocID] = op.Name
			}
		}
	}
	s.catalog = loadCatalog()
	for name, op := range s.catalog {
		if _, ok := s.byName[name]; !ok {
			s.byName[name] = OpMeta{Name: name}
		}
		for _, id := range op.IDs {
			s.byDocID[id[0]] = name
		}
	}
	s.registerHandlers()
	return s
}

type Metrics struct {
	Total    uint64 `json:"total_requests"`
	Unknown  uint64 `json:"unknown_operations"`
	Unimplemented uint64 `json:"unimplemented_operations"`
	Implemented   uint64 `json:"implemented_operations"`
	RegisteredOps int `json:"registered_operations"`
	HandledOps    int `json:"handled_operations"`
}

func (s *Service) Metrics() Metrics {
	return Metrics{Total: s.totalOps.Load(), Unknown: s.unknownOps.Load(), Unimplemented: s.fallbackOps.Load(), Implemented: s.implOps.Load(), RegisteredOps: len(s.byName), HandledOps: len(s.handlers)}
}

// servable reports whether at least one top-level field has a resolver.
func (s *Service) servable(op catalogOp) bool {
	for f := range op.Shape {
		if _, ok := roots[f]; ok {
			return true
		}
	}
	return false
}

func (s *Service) HasHandler(op string) bool { _, ok := s.handlers[op]; return ok }

func (s *Service) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) writeGraphQLError(w http.ResponseWriter, status int, code, message, op string) {
	if op != "" {
		w.Header().Set("X-Private-GraphQL-Operation", op)
	}
	s.writeJSON(w, status, map[string]any{
		"data": nil,
		"errors": []map[string]any{{
			"message": message,
			"extensions": map[string]any{"code": code},
		}},
	})
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.totalOps.Add(1)
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	req, err := ParseRequest(r)
	if err != nil {
		s.writeGraphQLError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), "")
		return
	}

	// Resolve optional access token. Invalid/unknown tokens leave the request anonymous;
	// handlers that require a user return UNAUTHORIZED.
	if req.AccessToken != "" {
		if p, err := s.Auth.Resolve(r.Context(), req.AccessToken); err == nil {
			// Device tokens may be bound to a user (device owner); expose that user to handlers.
			if p.User == nil && p.DeviceID != "" {
				if d, derr := s.Store.DeviceByID(r.Context(), p.DeviceID); derr == nil && d.UserID != "" {
					if u, uerr := s.Store.UserByID(r.Context(), d.UserID); uerr == nil && !u.Disabled {
						p.User = &u
					}
				}
			}
			r = r.WithContext(WithPrincipal(r.Context(), p))
		}
	}

	op := ""
	if req.DocID != "" {
		op = s.byDocID[req.DocID]
	}
	if op == "" && req.OperationName != "" {
		if _, ok := s.byName[req.OperationName]; ok {
			op = req.OperationName
		}
	}
	if op == "" {
		// Not in the persisted-query catalogue extracted from the system APKs.
		s.unknownOps.Add(1)
		s.Log.Warn("graphql unknown operation", "doc_id", req.DocID, "operation", req.OperationName, "app", req.AppHint, "keys", req.RawKeys)
		varsJSON, _ := json.Marshal(req.Variables)
		ctx, cancel := context.WithTimeout(r.Context(), 3e9)
		_ = s.Store.InsertUnknownOperation(ctx, req.DocID, req.OperationName, "unknown:"+req.AppHint, varsJSON)
		cancel()
		w.Header().Set("X-Private-GraphQL-Unknown", "1")
		s.writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{}})
		return
	}

	h, ok := s.handlers[op]
	if cat, known := s.catalog[op]; !ok && known && s.servable(cat) {
		ok = true
		h = func(ctx context.Context, s *Service, req *Request) (any, error) { return s.runCatalog(ctx, op, cat, req) }
	}
	if !ok {
		// Known Meta operation, custom handler not yet written. Never fabricate errors:
		// return an empty data object so the client continues as far as possible, and
		// record the call for implementation.
		s.fallbackOps.Add(1)
		s.Log.Info("graphql unimplemented operation", "operation", op, "doc_id", req.DocID, "app", req.AppHint)
		varsJSON, _ := json.Marshal(req.Variables)
		ctx, cancel := context.WithTimeout(r.Context(), 3e9)
		_ = s.Store.InsertUnknownOperation(ctx, req.DocID, op, "unimplemented:"+req.AppHint, varsJSON)
		cancel()
		w.Header().Set("X-Private-GraphQL-Operation", op)
		w.Header().Set("X-Private-GraphQL-Unimplemented", "1")
		s.writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{}})
		return
	}

	data, err := h(r.Context(), s, req)
	if err != nil {
		w.Header().Set("X-Private-GraphQL-Operation", op)
		switch {
		case errors.Is(err, auth.ErrUnauthorized):
			s.writeGraphQLError(w, http.StatusOK, "UNAUTHORIZED", "Authentication required", op)
		case errors.Is(err, store.ErrNotFound):
			s.writeGraphQLError(w, http.StatusOK, "NOT_FOUND", "Object not found", op)
		default:
			s.Log.Error("graphql handler failed", "operation", op, "doc_id", req.DocID, "err", err)
			s.writeGraphQLError(w, http.StatusOK, "INTERNAL", "Internal server error", op)
		}
		return
	}
	s.implOps.Add(1)
	w.Header().Set("X-Private-GraphQL-Operation", op)
	s.writeJSON(w, http.StatusOK, map[string]any{"data": data})
}
