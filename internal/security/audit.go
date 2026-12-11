package security

import (
	"sync"
	"time"
)

// AuditEvent captures a zero-trust security enforcement event (blocked OCap DB write,
// blocked outbound SSRF/domain, blocked wp_mail, DLP secret redaction, CSRF failure, etc.).
type AuditEvent struct {
	Timestamp  time.Time `json:"timestamp"`
	EventType  string    `json:"event_type"` // "ocap_db_write", "ocap_net", "ocap_mail", "dlp_redact", "csrf_reject", "policy_update"
	PluginSlug string    `json:"plugin_slug"`
	Capability string    `json:"capability"`
	Target     string    `json:"target,omitempty"`
	Action     string    `json:"action"` // "blocked", "redacted", "updated"
	Detail     string    `json:"detail"`
}

// AuditLog is a lock-safe bounded ring buffer of security enforcement events with per-type counters.
type AuditLog struct {
	mu       sync.RWMutex
	maxSize  int
	events   []AuditEvent
	counters map[string]uint64
}

var defaultAudit = NewAuditLog(500)

// DefaultAudit returns the process-wide GoPress security audit log.
func DefaultAudit() *AuditLog {
	return defaultAudit
}

// NewAuditLog creates a bounded AuditLog holding at most maxSize recent events.
func NewAuditLog(maxSize int) *AuditLog {
	if maxSize <= 0 {
		maxSize = 500
	}
	return &AuditLog{
		maxSize:  maxSize,
		events:   make([]AuditEvent, 0, min(maxSize, 64)),
		counters: make(map[string]uint64),
	}
}

// Record appends a security audit event and increments its event-type counter.
func (a *AuditLog) Record(ev AuditEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.Action == "" {
		ev.Action = "blocked"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.counters[ev.EventType]++
	if len(a.events) >= a.maxSize {
		copy(a.events, a.events[1:])
		a.events[len(a.events)-1] = ev
	} else {
		a.events = append(a.events, ev)
	}
}

// List returns recent audit events newest-first, optionally filtered by plugin slug and/or event type.
func (a *AuditLog) List(pluginSlug, eventType string, limit int) []AuditEvent {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if limit <= 0 || limit > a.maxSize {
		limit = 100
	}
	out := make([]AuditEvent, 0, min(limit, len(a.events)))
	for i := len(a.events) - 1; i >= 0 && len(out) < limit; i-- {
		ev := a.events[i]
		if pluginSlug != "" && ev.PluginSlug != pluginSlug {
			continue
		}
		if eventType != "" && ev.EventType != eventType {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// Counts returns a snapshot of total security events grouped by EventType.
func (a *AuditLog) Counts() map[string]uint64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make(map[string]uint64, len(a.counters))
	for k, v := range a.counters {
		out[k] = v
	}
	return out
}
