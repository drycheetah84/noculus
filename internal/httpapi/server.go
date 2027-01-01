package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/calls"
	"github.com/quest-private/meta-backend/internal/config"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/rtcmsg"
	"github.com/quest-private/meta-backend/internal/store"
)

type Server struct {
	Cfg       config.Config
	Store     *store.Store
	Auth      *auth.Service
	PKI       *pki.Authority
	Blob      *blob.Store
	Graph     *graphapi.Service
	Log       *slog.Logger
	StartedAt time.Time
	mux       *http.ServeMux

	logins    auth.Limiter // password sign-ins by account and address
	pins      auth.Limiter // PIN checks by user, cast PINs by link
	codes     auth.Limiter // sign-in codes made and guessed, by address
	uploads   keyLock
	bridges   bridges
	chatNotes chatNotes
	live      liveHub
	calls     atomic.Pointer[calls.Server]
	inCall    callsInUse
	webCalls  webCalls
	packer    *rtcmsg.Packer // through callPacker
	packOnce  sync.Once

	reqTotal     atomic.Uint64
	inflight     atomic.Int64
	mu           sync.Mutex
	routeCounts  map[string]uint64
	statusCounts map[int]uint64
	graphCounts  map[string]uint64
	unknownPaths map[string]bool
}

func New(cfg config.Config, st *store.Store, ah *auth.Service, authority *pki.Authority, bl *blob.Store, g *graphapi.Service, log *slog.Logger) *Server {
	s := &Server{
		Cfg: cfg, Store: st, Auth: ah, PKI: authority, Blob: bl, Graph: g, Log: log, StartedAt: time.Now(),
		routeCounts: map[string]uint64{}, statusCounts: map[int]uint64{}, graphCounts: map[string]uint64{}, unknownPaths: map[string]bool{},
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	mux := http.NewServeMux()
	s.mux = mux

	// Meta GraphQL (all schemas/hosts)
	mux.Handle("GET /graphql", s.Graph)
	mux.Handle("POST /graphql", s.Graph)
	mux.Handle("GET /graphql/", s.Graph)
	mux.Handle("POST /graphql/", s.Graph)

	// DeviceAuthServer protocol (graph.facebook-hardware.com)
	mux.HandleFunc("POST /ota_request", s.handleOTARequestChallenge)
	mux.HandleFunc("POST /login_request", s.handleLoginRequestChallenge)
	mux.HandleFunc("POST /register", s.handleDeviceRegister)
	mux.HandleFunc("POST /login", s.handleLoginDispatch)
	mux.HandleFunc("POST /remote_provisioning_registration_request", s.handleRemoteProvisioningChallengeRequest)
	mux.HandleFunc("POST /remote_provisioning_register", s.handleRemoteProvisioningRegister)
	// Server signing public key used for JWT packages (OTA patch anchor for
	// DeviceCertServerConstants.FRL_EUREKA_SERVER_KEY) and for AppSafety JWT verification.
	mux.HandleFunc("GET /pki/server-signing.pub.pem", s.handleServerSigningPubPEM)
	mux.HandleFunc("GET /ping", s.handlePing)
	mux.HandleFunc("POST /ping", s.handlePing)

	// Telemetry / logging sinks
	mux.HandleFunc("POST /logging_client_events", s.handleLoggingEvents)
	mux.HandleFunc("POST /logging_client_events/", s.handleLoggingEvents)
	mux.HandleFunc("POST /mobile/parfait_telemetry_report", s.handleTelemetrySink)
	mux.HandleFunc("POST /mobile/parfait_trace_upload", s.handleTelemetrySink)
	mux.HandleFunc("POST /mobile/parfait_trace_upload/", s.handleTelemetrySink)
	mux.HandleFunc("POST /pacific_day_zero_update_complete", s.handleSimpleOK)
	mux.HandleFunc("POST /oculus_package_parts", s.handlePackagePartUpload)
	mux.HandleFunc("POST /oculus_package_parts/", s.handlePackagePartUpload)

	// App account API (replacement for auth.meta.com login)
	mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/me", s.handleMe)
	mux.HandleFunc("GET /api/v1/apps", s.handlePublicApps)

	// Horizon account REST compatibility (graph.oculus.com)
	s.authCompatRoutes(mux)

	s.deviceServiceRoutes(mux)

	// Content delivery
	mux.HandleFunc("GET /binaries/download/{id}", s.handleBinaryDownload)
	mux.HandleFunc("HEAD /binaries/download/{id}", s.handleBinaryDownload)
	mux.HandleFunc("GET /assets/download/{sha}", s.handleAssetDownload)
	mux.HandleFunc("HEAD /assets/download/{sha}", s.handleAssetDownload)
	mux.HandleFunc("GET /backups/download/{id}", s.handleBackupDownload)
	mux.HandleFunc("HEAD /backups/download/{id}", s.handleBackupDownload)

	// OS updates (OSUpdater /firmware_ota_update + update_engine payload streaming)
	mux.HandleFunc("GET /firmware_ota_update", s.handleFirmwareOTAUpdate)
	mux.HandleFunc("GET /ota/payload/{id}", s.handleOTAPayload)
	mux.HandleFunc("HEAD /ota/payload/{id}", s.handleOTAPayload)

	// PKI distribution
	mux.HandleFunc("GET /pki/root.pem", s.handleRootPEM)
	mux.HandleFunc("GET /pki/intermediate.pem", s.handleIntermediatePEM)
	mux.HandleFunc("GET /pki/crl", s.handleCRL)
	mux.HandleFunc("GET /.well-known/meta-private/root.pem", s.handleRootPEM)

	// Website
	s.siteRoutes(mux)

	// Admin API
	s.adminRoutes(mux)
	s.adminSDKRoutes(mux)
	s.adminOpsRoutes(mux)

	// Health / metrics
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
}

func (s *Server) Handler() http.Handler {
	return normalize(s.middleware(s.mux))
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(p)
}

func requestID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return "req-" + hex.EncodeToString(b)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Behind a proxy on this machine every visitor has the same address,
		// and the limits on password guesses would hit all of them at once.
		if h := s.Cfg.ClientIPHeader; h != "" {
			if peer := net.ParseIP(clientIP(r)); peer != nil && peer.IsLoopback() {
				if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(h))); ip != nil {
					r.RemoteAddr = net.JoinHostPort(ip.String(), "0")
				}
			}
		}
		ctx := r.Context()
		limit := 5 * time.Minute
		if longTransfer(r.URL.Path) {
			limit = longTimeout
		}
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		r = r.WithContext(ctx)
		r = s.tidyPath(r)
		rid := r.Header.Get("X-Request-Id")
		if rid == "" {
			rid = requestID()
		}
		w.Header().Set("X-Request-Id", rid)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		s.reqTotal.Add(1)
		s.inflight.Add(1)
		defer s.inflight.Add(-1)
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("panic in http handler", "request_id", rid, "path", r.URL.Path, "panic", fmt.Sprint(rec))
				if !sw.wrote {
					writeJSON(sw, http.StatusInternalServerError, map[string]any{"error": map[string]any{"message": "internal server error", "type": "InternalError", "code": 500}})
				}
			}
			dur := time.Since(start)
			s.recordRequest(r.Method, r.URL.Path, sw.status)
			s.Log.Info("http_request", "request_id", rid, "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", dur.Milliseconds(),
				"op", sw.Header().Get("X-Private-GraphQL-Operation"), "agent", clip(r.UserAgent(), 60))
		}()
		next.ServeHTTP(sw, r)
	})
}

var graphVersion = regexp.MustCompile(`^/v\d+(\.\d+)?/`)

// tidyPath accepts what Meta's servers accept: some system apps write
// "//graphql", and some put a version before the path. Redirecting them, as
// the router would, makes them lose the body of a POST.
func (s *Server) tidyPath(r *http.Request) *http.Request {
	p := r.URL.Path
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	if v := graphVersion.FindString(p); v != "" {
		if _, pattern := s.mux.Handler(&http.Request{Method: r.Method, URL: &url.URL{Path: p}, Host: "x"}); pattern == "/" {
			p = p[len(v)-1:]
		}
	}
	if p == r.URL.Path {
		return r
	}
	c := r.Clone(r.Context())
	c.URL.Path, c.URL.RawPath = p, ""
	return c
}

func (s *Server) recordRequest(method, path string, status int) {
	// Label with the matched pattern: raw paths contain ids and would make the
	// table grow without bound.
	if _, pattern := s.mux.Handler(&http.Request{Method: method, URL: &url.URL{Path: path}, Host: "x"}); pattern != "" {
		if _, p, ok := strings.Cut(pattern, " "); ok {
			pattern = p
		}
		path = pattern
	}
	s.mu.Lock()
	s.routeCounts[path]++
	s.statusCounts[status]++
	s.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, message, typ string, code int) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"message": message, "type": typ, "code": code},
	})
}

func decodeJSONBody(r *http.Request, dst any, maxBytes int64) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > maxBytes {
		return fmt.Errorf("body too large")
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return fmt.Errorf("empty body")
	}
	return json.Unmarshal(data, dst)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().UTC()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Pool.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "error": "database"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gm := s.Graph.Metrics()
	var b strings.Builder
	b.WriteString("# HELP meta_http_requests_total HTTP requests by route and status.\n# TYPE meta_http_requests_total counter\n")
	for route, n := range s.routeCounts {
		fmt.Fprintf(&b, "meta_http_requests_total{route=%q} %d\n", route, n)
	}
	b.WriteString("# HELP meta_http_responses_total HTTP responses by status class.\n# TYPE meta_http_responses_total counter\n")
	for st, n := range s.statusCounts {
		fmt.Fprintf(&b, "meta_http_responses_total{status=%q} %d\n", fmt.Sprintf("%d", st), n)
	}
	fmt.Fprintf(&b, "# HELP meta_http_requests_sum total requests seen.\n# TYPE meta_http_requests_sum counter\nmeta_http_requests_sum %d\n", s.reqTotal.Load())
	fmt.Fprintf(&b, "meta_http_inflight %d\n", s.inflight.Load())
	fmt.Fprintf(&b, "meta_graphql_requests_total %d\nmeta_graphql_unknown_operations_total %d\nmeta_graphql_unimplemented_operations_total %d\nmeta_graphql_implemented_operations_total %d\nmeta_graphql_registered_operations %d\nmeta_graphql_handled_operations %d\n",
		gm.Total, gm.Unknown, gm.Unimplemented, gm.Implemented, gm.RegisteredOps, gm.HandledOps)
	b.WriteString("# HELP meta_uptime_seconds Process uptime.\n# TYPE meta_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "meta_uptime_seconds %.0f\n", time.Since(s.StartedAt).Seconds())
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}
