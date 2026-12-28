package config

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/localpki"
)

const (
	publishedComposeSecret = "zakura-local-dev-secret-change-me-0123456789abcdef"
	publishedReadmeSecret  = "replace-with-at-least-32-random-bytes"
)

type Config struct {
	DevHTTP               bool
	DeviceIssuer          *localpki.DeviceIssuer
	RunnerURL             string
	NodeUpdateURL         string
	ListenAddr            string
	DatabaseURL           string
	DataDir               string
	Secret                string
	PublicURL             string
	WebURL                string
	CORSAllowedOrigins    []string
	Edition               string
	MultiTenant           bool
	AllowPrivateUpstreams bool
	AutoMigrate           bool
	ReadTimeout           time.Duration
	WriteTimeout          time.Duration
	TrustedProxyCIDRs     []netip.Prefix
}

func Load() (Config, error) {
	multiTenant, err := boolEnv("MULTI_TENANT", false)
	if err != nil {
		return Config{}, err
	}
	autoMigrate, err := boolEnv("AUTO_MIGRATE", true)
	if err != nil {
		return Config{}, err
	}
	readTimeout, err := durationEnv("HTTP_READ_TIMEOUT", 15*time.Second)
	if err != nil {
		return Config{}, err
	}
	writeTimeout, err := durationEnvAllowZero("HTTP_WRITE_TIMEOUT", 0)
	if err != nil {
		return Config{}, err
	}
	trustedProxyCIDRs, err := prefixListEnv("TRUSTED_PROXY_CIDRS")
	if err != nil {
		return Config{}, err
	}
	corsAllowedOrigins, err := originListEnv("CORS_ALLOWED_ORIGINS")
	if err != nil {
		return Config{}, err
	}
	edition := env("ZAKURA_EDITION", "oss")
	publicURL := strings.TrimRight(env("PUBLIC_BASE_URL", "https://localhost:8787"), "/")
	webURL := strings.TrimRight(env("WEB_PUBLIC_URL", "https://localhost:3001"), "/")
	defaultAllowPrivate := (!multiTenant && edition == "oss") || isLoopbackBaseURL(publicURL) || isLoopbackBaseURL(webURL)
	allowPrivateUpstreams, err := boolEnv("ALLOW_PRIVATE_UPSTREAMS", defaultAllowPrivate)
	if err != nil {
		return Config{}, err
	}
	dev := os.Getenv("ZAKURA_DEV_HTTP") == "1"
	addr := ":8787"
	if dev {
		addr = "127.0.0.1:8787"
	}
	c := Config{
		DevHTTP:               dev,
		RunnerURL:             strings.TrimRight(env("ZAKURA_RUNNER_URL", ""), "/"),
		NodeUpdateURL:         strings.TrimRight(env("ZAKURA_NODE_UPDATE_URL", ""), "/"),
		ListenAddr:            env("LISTEN_ADDR", addr),
		DatabaseURL:           env("DATABASE_URL", "file:./data/zakura.db"),
		DataDir:               env("DATA_DIR", ""),
		Secret:                os.Getenv("ZAKURA_SECRET"),
		PublicURL:             publicURL,
		WebURL:                webURL,
		CORSAllowedOrigins:    corsAllowedOrigins,
		Edition:               edition,
		MultiTenant:           multiTenant,
		AllowPrivateUpstreams: allowPrivateUpstreams,
		AutoMigrate:           autoMigrate,
		ReadTimeout:           readTimeout,
		WriteTimeout:          writeTimeout,
		TrustedProxyCIDRs:     trustedProxyCIDRs,
	}
	if len(c.Secret) < 32 {
		return Config{}, errors.New("ZAKURA_SECRET must contain at least 32 bytes")
	}
	normalizedSecret := strings.TrimSpace(c.Secret)
	if normalizedSecret == publishedComposeSecret || normalizedSecret == publishedReadmeSecret {
		return Config{}, errors.New("ZAKURA_SECRET must not use a published placeholder value")
	}
	if !validDatabaseTransport(c.DatabaseURL, dev) {
		return Config{}, errors.New("PostgreSQL TCP connections require sslmode=verify-full")
	}
	if err := validBaseURL(c.PublicURL); err != nil {
		return Config{}, errors.New("invalid PUBLIC_BASE_URL")
	}
	if err := validBaseURL(c.WebURL); err != nil {
		return Config{}, errors.New("invalid WEB_PUBLIC_URL")
	}
	for _, base := range []string{c.RunnerURL, c.NodeUpdateURL} {
		if base != "" && (validBaseURL(base) != nil || !strings.HasPrefix(base, "https://")) {
			return Config{}, errors.New("invalid HTTPS runner or node update URL")
		}
	}
	if c.Edition != "oss" && c.Edition != "saas" {
		return Config{}, errors.New("ZAKURA_EDITION must be oss or saas")
	}
	if file := os.Getenv("ZAKURA_RUNNER_ISSUER_FILE"); file != "" {
		if c.RunnerURL == "" || c.DevHTTP {
			return Config{}, errors.New("device signing requires a dedicated TLS listener")
		}
		c.DeviceIssuer, err = localpki.LoadDeviceIssuer(file, os.Getenv("ZAKURA_RUNNER_SERVER_CA_FILE"))
		if err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

func env(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}
func boolEnv(k string, fallback bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return false, errors.New(k + " must be true or false")
	}
	return parsed, nil
}
func durationEnv(k string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, errors.New(k + " must be a positive duration")
	}
	return d, nil
}
func durationEnvAllowZero(k string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, errors.New(k + " must be a non-negative duration")
	}
	return d, nil
}
func prefixListEnv(k string) ([]netip.Prefix, error) {
	raw := strings.TrimSpace(os.Getenv(k))
	if raw == "" {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0, strings.Count(raw, ",")+1)
	for _, value := range strings.Split(raw, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil {
			return nil, errors.New(k + " must be a comma-separated list of IP prefixes")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}
func originListEnv(k string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv(k))
	if raw == "" {
		return nil, nil
	}
	origins := make([]string, 0, strings.Count(raw, ",")+1)
	for _, value := range strings.Split(raw, ",") {
		trimmed := strings.TrimRight(strings.TrimSpace(value), "/")
		if trimmed == "" {
			continue
		}
		if err := validBaseURL(trimmed); err != nil {
			return nil, errors.New(k + " must be a comma-separated list of http(s) origins")
		}
		origins = append(origins, trimmed)
	}
	return origins, nil
}
func validBaseURL(raw string) error {
	_, err := transport.BaseURL(raw)
	if err != nil {
		return errors.New("invalid base URL")
	}
	return nil
}

// lib/pq's weaker modes can encrypt a connection without validating the server.
// A Unix socket is local. A Docker service name still requires host verification.
func validDatabaseTransport(raw string, dev bool) bool {
	if !strings.HasPrefix(raw, "postgres://") && !strings.HasPrefix(raw, "postgresql://") {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["sslmode"]) > 1 || len(q["host"]) > 1 {
		return false
	}
	if q.Get("sslmode") == "verify-full" {
		return true
	}
	if q.Has("hostaddr") || q.Has("service") {
		return false
	}
	if q.Has("host") {
		return u.Host == "" && strings.HasPrefix(q.Get("host"), "/") && !strings.Contains(q.Get("host"), ",")
	}
	return dev && transport.Loopback(u.Hostname())
}

func isLoopbackBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(strings.Trim(u.Hostname(), "[]")), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}
