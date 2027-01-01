package config

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr        string
	DatabasePath      string
	PublicBaseURL     string
	AdminToken        string
	DataDir           string
	PKIDir            string
	TLSCertFile       string
	TLSKeyFile        string
	LogLevel          slog.Level
	SessionTTL        time.Duration
	DeviceSessionTTL  time.Duration
	MaxUploadBytes    int64
	UserQuotaBytes    int64
	RegistrationOpen  bool
	MaxOTAUploadBytes int64
	OTAUpdateInterval int64
	OTARequireDevice  bool
	ClientIPHeader    string
	PatchHosts        string
	PatchStrings      string
	PatchBundles      string
	GatewayListen     string // a port of its own for the gateway, such as ":8443"
	GatewayHost       string
	CallsListen       string // the port for sound and pictures of calls, UDP and TCP, such as ":8444"
	CallsIP           string // the address that others reach it at
	CallsDictionary   string // opens what newer headsets compress, if the file is there
	CloudflareToken   string // edits the DNS of GatewayHost, for its certificate
}

func Load() (Config, error) {
	c := Config{
		ListenAddr:        env("META_LISTEN_ADDR", ":8080"),
		DatabasePath:      env("META_DATABASE_PATH", filepath.Join(env("META_DATA_DIR", "./data"), "noculus.db")),
		PublicBaseURL:     strings.TrimRight(env("META_PUBLIC_BASE_URL", "http://127.0.0.1:8080"), "/"),
		AdminToken:        os.Getenv("META_ADMIN_TOKEN"),
		DataDir:           env("META_DATA_DIR", "./data"),
		PKIDir:            env("META_PKI_DIR", "./pki"),
		TLSCertFile:       os.Getenv("META_TLS_CERT_FILE"),
		TLSKeyFile:        os.Getenv("META_TLS_KEY_FILE"),
		SessionTTL:        envDuration("META_SESSION_TTL", 30*24*time.Hour),
		DeviceSessionTTL:  envDuration("META_DEVICE_SESSION_TTL", 90*24*time.Hour),
		MaxUploadBytes:    envInt64("META_MAX_UPLOAD_BYTES", 4<<30),
		UserQuotaBytes:    envInt64("META_USER_QUOTA_BYTES", 50<<30),
		RegistrationOpen:  env("META_REGISTRATION_OPEN", "true") == "true",
		MaxOTAUploadBytes: envInt64("META_MAX_OTA_UPLOAD_BYTES", 16<<30),
		OTAUpdateInterval: envInt64("META_OTA_UPDATE_INTERVAL_MINUTES", 1440),
		OTARequireDevice:  env("META_OTA_REQUIRE_DEVICE_TOKEN", "true") == "true",
		ClientIPHeader:    os.Getenv("META_CLIENT_IP_HEADER"),
		PatchHosts:        os.Getenv("META_PATCH_HOSTS"),
		PatchStrings:      os.Getenv("META_PATCH_STRINGS"),
		PatchBundles:      os.Getenv("META_PATCH_BUNDLES"),
		GatewayListen:     os.Getenv("META_GATEWAY_LISTEN"),
		GatewayHost:       os.Getenv("META_GATEWAY_HOST"),
		CloudflareToken:   os.Getenv("META_CLOUDFLARE_TOKEN"),
		CallsDictionary:   env("META_CALLS_DICTIONARY", filepath.Join(env("META_DATA_DIR", "./data"), "calls.dict")),
		CallsListen:       os.Getenv("META_CALLS_LISTEN"),
		CallsIP:           os.Getenv("META_CALLS_IP"),
	}
	if c.AdminToken == "" {
		return c, errors.New("META_ADMIN_TOKEN is required")
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return c, errors.New("META_TLS_CERT_FILE and META_TLS_KEY_FILE must be set together")
	}
	switch strings.ToLower(env("META_LOG_LEVEL", "info")) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		c.LogLevel = slog.LevelInfo
	}
	return c, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	return def
}

func envInt64(k string, def int64) int64 {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}
