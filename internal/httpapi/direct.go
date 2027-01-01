package httpapi

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// Presence keeps one connection open in both directions, which Cloudflare
// doesn't pass on. So the gateway has a door of its own, straight on the
// internet: META_GATEWAY_LISTEN (":8443") for META_GATEWAY_HOST. Nothing else
// answers there. Its certificate needs META_CLOUDFLARE_TOKEN, a key that may
// edit the DNS of the host's domain.

// RunGateway keeps the door open until ctx ends. While something else uses the
// port, it tries again every minute.
func (s *Server) RunGateway(ctx context.Context) {
	host := s.Cfg.GatewayHost
	if s.Cfg.GatewayListen == "" || host == "" {
		return
	}
	cert := &dnsCert{host: host, dir: filepath.Join(s.Cfg.DataDir, "acme"), token: s.Cfg.CloudflareToken, api: "https://api.cloudflare.com/client/v4"}
	if cert.token == "" {
		s.Log.Warn("the gateway has no key for Cloudflare, so its certificate can't be renewed")
		cert.load()
	} else {
		go cert.keep(ctx, s.Log.Warn)
	}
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
		srv := s.gatewayServer(&tls.Config{GetCertificate: cert.get, MinVersion: tls.VersionTLS12})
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
		// A headset that fell asleep or lost its network doesn't say goodbye.
		HTTP2:          &http.HTTP2Config{SendPingTimeout: 45 * time.Second, PingTimeout: 20 * time.Second},
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       log.New(io.Discard, "", 0), // scanners fail all day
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
