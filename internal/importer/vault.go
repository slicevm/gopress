package importer

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

var (
	ErrSessionNotFound = errors.New("importer: session not found or expired")
	ErrUnsupportedProto = errors.New("importer: unsupported remote protocol (use sftp, ftp, or local)")
)

// Credentials holds ephemeral remote FTP/SFTP + DB connection secrets strictly in memory.
// Security: Password fields carry json:"-" and are NEVER logged, stored on disk, or sent to any LLM.
type Credentials struct {
	Protocol     string `json:"protocol"` // "sftp", "ftp", or "local"
	FTPHost      string `json:"ftp_host"`
	FTPPort      int    `json:"ftp_port"`
	FTPUser      string `json:"ftp_user"`
	FTPPass      string `json:"-"`
	RemoteWPPath string `json:"remote_wp_path"` // e.g. "/var/www/html" or "/public_html"

	DBHost      string `json:"db_host"`
	DBPort      int    `json:"db_port"`
	DBUser      string `json:"db_user"`
	DBPass      string `json:"-"`
	DBName      string `json:"db_name"`
	TablePrefix string `json:"table_prefix"`

	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SecretValues returns sensitive strings so callers can register them with DLP redactors.
func (c *Credentials) SecretValues() []string {
	var out []string
	if len(c.FTPPass) >= 4 {
		out = append(out, c.FTPPass)
	}
	if len(c.DBPass) >= 4 {
		out = append(out, c.DBPass)
	}
	return out
}

// Vault stores ephemeral import credentials in memory with automatic TTL expiration.
type Vault struct {
	mu       sync.RWMutex
	sessions map[string]*Credentials
	ttl      time.Duration
}

// NewVault constructs an ephemeral credential vault (default 30 min TTL).
func NewVault(ttl time.Duration) *Vault {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return &Vault{
		sessions: make(map[string]*Credentials),
		ttl:      ttl,
	}
}

// Put stores credentials under a random job ID and returns the job ID.
func (v *Vault) Put(c Credentials) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id := "imp_" + hex.EncodeToString(b)
	now := time.Now()
	c.CreatedAt = now
	c.ExpiresAt = now.Add(v.ttl)
	if c.TablePrefix == "" {
		c.TablePrefix = "wp_"
	}
	if c.FTPPort == 0 {
		if c.Protocol == "sftp" {
			c.FTPPort = 22
		} else {
			c.FTPPort = 21
		}
	}
	if c.DBPort == 0 {
		c.DBPort = 3306
	}
	v.mu.Lock()
	v.sessions[id] = &c
	v.mu.Unlock()
	return id
}

// Get returns credentials for jobID if valid and unexpired.
func (v *Vault) Get(jobID string) (*Credentials, error) {
	v.mu.RLock()
	c, ok := v.sessions[jobID]
	v.mu.RUnlock()
	if !ok || time.Now().After(c.ExpiresAt) {
		v.Wipe(jobID)
		return nil, ErrSessionNotFound
	}
	return c, nil
}

// Wipe zeros out and removes credentials immediately.
func (v *Vault) Wipe(jobID string) {
	v.mu.Lock()
	if c, ok := v.sessions[jobID]; ok {
		c.FTPPass = ""
		c.DBPass = ""
		delete(v.sessions, jobID)
	}
	v.mu.Unlock()
}
