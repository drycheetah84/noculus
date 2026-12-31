package httpapi

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// Presence keeps one connection open in both directions, which Cloudflare
// doesn't pass on. So the gateway also has a door of its own, straight on the
// internet: META_GATEWAY_LISTEN (":443") for META_GATEWAY_HOST. Nothing else
// answers there. The certificate comes from Let's Encrypt by itself.

// RunGateway keeps the door open until ctx ends. Without the right to use the
// port, or while something else does, it tries again every minute.
func (s *Server) RunGateway(ctx context.Context) {
	host := s.Cfg.GatewayHost
	if s.Cfg.GatewayListen == "" || host == "" {
		return
	}
	certs := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(host), Cache: autocert.DirCache(filepath.Join(s.Cfg.DataDir, "acme"))}
	for {
		l, err := net.Listen("tcp", s.Cfg.GatewayListen)
		if err != nil {
			s.Log.Warn("the gateway can't listen yet", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
				continue
			}
		}
		srv := s.gatewayServer(certs.TLSConfig())
		go func() {
			<-ctx.Done()
			_ = srv.Close()
		}()
		s.Log.Info("the gateway listens", "addr", s.Cfg.GatewayListen, "host", host)
		err = srv.ServeTLS(l, "", "")
		if ctx.Err() != nil {
			return
		}
		s.Log.Error("the gateway stopped", "err", err)
		time.Sleep(time.Second)
	}
}

func (s *Server) gatewayServer(t *tls.Config) *http.Server {
	host := s.Cfg.GatewayHost
	return &http.Server{
		TLSConfig:         t,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          nil,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name, _, _ := strings.Cut(r.Host, ":")
			if !strings.EqualFold(name, host) {
				http.NotFound(w, r)
				return
			}
			// Nobody stands in between, so the address is that of the socket.
			for _, h := range []string{"Cf-Connecting-Ip", "X-Forwarded-For", "X-Forwarded-Proto", "X-Real-Ip"} {
				r.Header.Del(h)
			}
			s.handleGateway(w, r)
		}),
	}
}
