package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds GoPress server, database, cache, WordPress security salts, and SliceVM sandbox settings.
type Config struct {
	ListenAddr   string
	OracleURL    string // Optional live PHP WordPress URL for side-by-side showcase/parity
	DBDriver     string // "mysql" or "sqlite"
	DBDSN        string
	TablePrefix  string
	SiteURL      string
	HomeURL      string
	ContentDir   string // Path containing themes/ and plugins/
	BundleDir    string // Path containing transpiled .cas / .ts bundles
	CacheURL     string // Optional Valkey/Redis RESP URL (valkey://, redis://, valkeys://, rediss://)
	CachePrefix  string // Key prefix for shared Valkey/Redis cache
	PageCacheTTL     int64  // Full-page anonymous edge cache TTL in seconds (0 disables)
	MemoCacheEnabled bool   // Purity-tracked fragment/REST/AJAX memoization (GOPRESS_MEMO_CACHE, default true)
	MemoCacheTTL     int64  // Purity-tracked memoization TTL in seconds (GOPRESS_MEMO_TTL, default 300)
	MemoCacheMaxMB   int    // Byte-capped L1 RAM limit for memoized payloads (GOPRESS_MEMO_MAX_MB, default 64)
	SliceMode    string // "slice" (SliceVM CLI/host) or "auto"
	SliceFuel    uint64 // Deterministic per-request CPU fuel limit
	SliceMemory  uint64 // Per-isolate heap cap in bytes
	MailHost     string
	MailPort     int
	MailFrom     string
	Salts        Salts
	Debug        bool
}

// Salts mirrors WordPress wp-config.php authentication & nonce keys/salts.
type Salts struct {
	AuthKey         string
	SecureAuthKey   string
	LoggedInKey     string
	NonceKey        string
	AuthSalt        string
	SecureAuthSalt  string
	LoggedInSalt    string
	NonceSalt       string
}

// SecretList returns all secret strings for DLP redaction.
func (c *Config) SecretList() []string {
	raw := []string{
		c.Salts.AuthKey, c.Salts.SecureAuthKey, c.Salts.LoggedInKey, c.Salts.NonceKey,
		c.Salts.AuthSalt, c.Salts.SecureAuthSalt, c.Salts.LoggedInSalt, c.Salts.NonceSalt,
	}
	var out []string
	for _, s := range raw {
		if len(s) >= 8 {
			out = append(out, s)
		}
	}
	return out
}

// FromEnv builds a Config from environment variables with dev defaults matching env/docker-compose.yml.
func FromEnv() *Config {
	return &Config{
		ListenAddr:  envOr("GOPRESS_ADDR", ":8080"),
		OracleURL:   strings.TrimRight(envOrExplicit("GOPRESS_ORACLE_URL", "http://localhost:8081"), "/"),
		DBDriver:    strings.ToLower(envOr("GOPRESS_DB_DRIVER", "mysql")),
		DBDSN:       envOr("GOPRESS_DB_DSN", "wordpress:wordpress_dev_pass@tcp(127.0.0.1:3307)/wordpress?parseTime=true&charset=utf8mb4"),
		TablePrefix: envOr("GOPRESS_TABLE_PREFIX", "wp_"),
		SiteURL:     strings.TrimRight(envOr("GOPRESS_SITE_URL", "http://localhost:8080"), "/"),
		HomeURL:     strings.TrimRight(envOr("GOPRESS_HOME_URL", "http://localhost:8080"), "/"),
		ContentDir:   envOr("GOPRESS_CONTENT_DIR", "reference"),
		BundleDir:    envOr("GOPRESS_BUNDLE_DIR", "bundles"),
		CacheURL:     envOr("GOPRESS_CACHE_URL", ""),
		CachePrefix:  envOr("GOPRESS_CACHE_PREFIX", "gopress:"),
		PageCacheTTL:     envInt64Or("GOPRESS_PAGE_CACHE_TTL", 60),
		MemoCacheEnabled: envBoolOr("GOPRESS_MEMO_CACHE", true),
		MemoCacheTTL:     envInt64Or("GOPRESS_MEMO_TTL", 300),
		MemoCacheMaxMB:   int(envInt64Or("GOPRESS_MEMO_MAX_MB", 64)),
		SliceMode:    envOr("GOPRESS_SLICE_MODE", "auto"),
		SliceFuel:   200_000_000,
		SliceMemory: 512 * 1024 * 1024,
		MailHost:    envOr("GOPRESS_MAIL_HOST", "127.0.0.1"),
		MailPort:    1025,
		MailFrom:    envOr("GOPRESS_MAIL_FROM", "wordpress@gopress.local"),
		Debug:       envOr("GOPRESS_DEBUG", "true") == "true",
		Salts: Salts{
			AuthKey:        envOr("WORDPRESS_AUTH_KEY", "gopress-dev-auth-key-0123456789abcdef"),
			SecureAuthKey:  envOr("WORDPRESS_SECURE_AUTH_KEY", "gopress-dev-secure-auth-key-0123456789abcdef"),
			LoggedInKey:    envOr("WORDPRESS_LOGGED_IN_KEY", "gopress-dev-logged-in-key-0123456789abcdef"),
			NonceKey:       envOr("WORDPRESS_NONCE_KEY", "gopress-dev-nonce-key-0123456789abcdef"),
			AuthSalt:       envOr("WORDPRESS_AUTH_SALT", "gopress-dev-auth-salt-0123456789abcdef"),
			SecureAuthSalt: envOr("WORDPRESS_SECURE_AUTH_SALT", "gopress-dev-secure-auth-salt-0123456789abcdef"),
			LoggedInSalt:   envOr("WORDPRESS_LOGGED_IN_SALT", "gopress-dev-logged-in-salt-0123456789abcdef"),
			NonceSalt:      envOr("WORDPRESS_NONCE_SALT", "gopress-dev-nonce-salt-0123456789abcdef"),
		},
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envOrExplicit distinguishes an unset env var (uses fallback) from an explicitly empty env var (returns "").
func envOrExplicit(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
	}
	return fallback
}

func envInt64Or(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

func envBoolOr(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}
