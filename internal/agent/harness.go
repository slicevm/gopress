package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Session holds multi-turn conversation state + scratchpad for an agent session,
// with automatic context compaction and optional JSON disk persistence so long coding tasks survive restarts.
type Session struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"user_id"`
	Mode      Mode      `json:"mode"`
	Messages  []Message `json:"messages"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionSummary is a lightweight metadata projection returned to the Admin SPA session picker.
type SessionSummary struct {
	ID           string    `json:"id"`
	Mode         Mode      `json:"mode"`
	MessageCount int       `json:"message_count"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// SessionStore manages bounded agent sessions with automatic compaction and optional disk persistence.
type SessionStore struct {
	mu         sync.RWMutex
	sessions   map[string]*Session
	maxMsgs    int
	persistDir string
}

func NewSessionStore(maxMsgs int) *SessionStore {
	if maxMsgs <= 0 {
		maxMsgs = 28
	}
	return &SessionStore{
		sessions: make(map[string]*Session),
		maxMsgs:  maxMsgs,
	}
}

// NewPersistentSessionStore creates a SessionStore backed by JSON files under persistDir.
func NewPersistentSessionStore(maxMsgs int, persistDir string) *SessionStore {
	s := NewSessionStore(maxMsgs)
	if strings.TrimSpace(persistDir) != "" {
		s.persistDir = persistDir
		s.loadFromDisk()
	}
	return s
}

func (s *SessionStore) loadFromDisk() {
	if s.persistDir == "" {
		return
	}
	ents, err := os.ReadDir(s.persistDir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.persistDir, e.Name()))
		if err != nil {
			continue
		}
		var sess Session
		if json.Unmarshal(raw, &sess) == nil && sess.ID != "" {
			s.sessions[sess.ID] = &sess
		}
	}
}

func (s *SessionStore) saveLocked(sess *Session) {
	if s.persistDir == "" || sess == nil {
		return
	}
	if err := os.MkdirAll(s.persistDir, 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(s.persistDir, sanitizeSessionID(sess.ID)+".json"), raw, 0o600)
}

func (s *SessionStore) GetOrCreate(sessionID string, userID int64, mode Mode) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != "" {
		if existing, ok := s.sessions[sessionID]; ok && existing.UserID == userID && existing.Mode == mode {
			existing.UpdatedAt = time.Now().UTC()
			return existing
		}
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := sessionID
	if id == "" {
		id = "sess_" + hex.EncodeToString(b[:])
	}
	sess := &Session{
		ID:        id,
		UserID:    userID,
		Mode:      mode,
		UpdatedAt: time.Now().UTC(),
	}
	s.sessions[id] = sess
	s.saveLocked(sess)
	return sess
}

// ListForUser returns session summaries belonging to userID sorted newest-first.
func (s *SessionStore) ListForUser(userID int64, mode Mode) []SessionSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []SessionSummary
	for _, sess := range s.sessions {
		if sess.UserID != userID {
			continue
		}
		if mode != "" && sess.Mode != mode {
			continue
		}
		out = append(out, SessionSummary{
			ID:           sess.ID,
			Mode:         sess.Mode,
			MessageCount: len(sess.Messages),
			UpdatedAt:    sess.UpdatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (s *SessionStore) Delete(sessionID string, userID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.sessions[sessionID]; ok && existing.UserID == userID {
		delete(s.sessions, sessionID)
		if s.persistDir != "" {
			_ = os.Remove(filepath.Join(s.persistDir, sanitizeSessionID(sessionID)+".json"))
		}
		return true
	}
	return false
}

// AppendAndCompact appends new turn messages and compacts older tool outputs when
// the session exceeds maxMsgs (mirroring modern Claude Code / Anthropic compaction).
func (s *SessionStore) AppendAndCompact(sess *Session, msgs ...Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.Messages = append(sess.Messages, msgs...)
	sess.UpdatedAt = time.Now().UTC()

	if len(sess.Messages) > s.maxMsgs {
		keepRecent := s.maxMsgs - 4
		if keepRecent < 6 {
			keepRecent = 6
		}
		older := sess.Messages[:len(sess.Messages)-keepRecent]
		recent := sess.Messages[len(sess.Messages)-keepRecent:]

		var summaryParts []string
		for _, m := range older {
			if m.Role == "user" {
				summaryParts = append(summaryParts, "User asked: "+truncateStr(m.Content, 140))
			} else if m.Role == "tool" {
				summaryParts = append(summaryParts, fmt.Sprintf("Tool %s -> %s", m.Name, truncateStr(m.Content, 120)))
			} else if m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
				summaryParts = append(summaryParts, "Assistant: "+truncateStr(m.Content, 140))
			}
		}
		compacted := Message{
			Role:    "system",
			Content: "[Compacted earlier session history]\n" + strings.Join(summaryParts, "\n"),
		}
		sess.Messages = append([]Message{compacted}, recent...)
	}
	s.saveLocked(sess)
}

// ToolHook allows pre/post policy enforcement, doom-loop detection, and telemetry on every tool call.
type ToolHook interface {
	PreToolUse(ctx context.Context, mode Mode, toolName string, args map[string]any) error
	PostToolUse(ctx context.Context, mode Mode, toolName string, trace ToolTrace)
}

// DoomLoopDetector detects when an LLM repeats the exact same failing tool call consecutively
// and returns a structured corrective nudge instead of wasting tokens in an infinite loop.
type DoomLoopDetector struct {
	lastKey   string
	sameCount int
}

func (d *DoomLoopDetector) Record(toolName, rawArgs, status string) (tripped bool) {
	if status != "error" && status != "blocked" {
		d.lastKey = ""
		d.sameCount = 0
		return false
	}
	key := toolName + "::" + strings.TrimSpace(rawArgs)
	if key == d.lastKey {
		d.sameCount++
	} else {
		d.lastKey = key
		d.sameCount = 1
	}
	return d.sameCount >= 2
}

func truncateStr(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
