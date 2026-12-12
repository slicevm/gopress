package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Session holds multi-turn conversation state + scratchpad for an agent session,
// with automatic context compaction so long coding tasks never overflow the context window.
type Session struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"user_id"`
	Mode      Mode      `json:"mode"`
	Messages  []Message `json:"messages"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionStore manages bounded in-memory agent sessions with automatic compaction.
type SessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	maxMsgs  int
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
	return sess
}

func (s *SessionStore) Delete(sessionID string, userID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.sessions[sessionID]; ok && existing.UserID == userID {
		delete(s.sessions, sessionID)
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

	if len(sess.Messages) <= s.maxMsgs {
		return
	}
	// Preserve the most recent (maxMsgs - 4) messages and summarize earlier messages into one compact note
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
