package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/config"
	"github.com/quest-private/meta-backend/internal/database"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/httpapi"
	"github.com/quest-private/meta-backend/internal/pki"
	"github.com/quest-private/meta-backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	st := store.New(pool)
	ah := auth.New(st, cfg.SessionTTL)
	authority, err := pki.LoadOrCreate(cfg.PKIDir)
	if err != nil {
		return fmt.Errorf("pki init: %w", err)
	}
	bl, err := blob.New(filepath.Join(cfg.DataDir, "blobstore"))
	if err != nil {
		return fmt.Errorf("blob store init: %w", err)
	}
	g := graphapi.NewService(st, ah, authority, bl, logger, cfg.PublicBaseURL)
	g.OpenRegistration = cfg.RegistrationOpen && cfg.RegistrationCode == ""
	api := httpapi.New(cfg, st, ah, authority, bl, g, logger)
	go api.RunJanitor(ctx)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		// ReadTimeout/WriteTimeout are intentionally 0: large APK/OTA uploads and downloads
		// are governed by per-route MaxBytesReader and request contexts.
	}

	errCh := make(chan error, 1)
	go func() {
		if cfg.TLSCertFile != "" {
			logger.Info("meta-backend listening with TLS", "addr", cfg.ListenAddr, "public_url", cfg.PublicBaseURL)
			errCh <- srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			logger.Info("meta-backend listening (plain HTTP; terminate TLS at reverse proxy in production)", "addr", cfg.ListenAddr, "public_url", cfg.PublicBaseURL)
			errCh <- srv.ListenAndServe()
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown incomplete", "err", err)
	}
	logger.Info("meta-backend stopped")
	return nil
}
