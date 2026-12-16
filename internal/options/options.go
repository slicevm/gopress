package options

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/phpser"
)

// isTransientOption returns true for ephemeral WordPress transient options (_transient_* / _site_transient_*),
// which are stored non-autoloaded in wp_options and should never invalidate autoloaded alloptions snapshots.
func isTransientOption(name string) bool {
	return strings.HasPrefix(name, "_transient_") || strings.HasPrefix(name, "_site_transient_")
}

// Store manages wp_options and WordPress transients with autoload caching, version tracking, and hooks.
type Store struct {
	wpdb     *db.WPDB
	hooks    *hooks.Registry
	mu       sync.RWMutex
	cache    map[string]string
	miss     map[string]bool
	snap     map[string]string // immutable cached snapshot; invalidated on mutation
	snapVer  uint64
	version  atomic.Uint64
}

// NewStore creates a Store backed by WPDB and hooks.
func NewStore(wpdb *db.WPDB, h *hooks.Registry) *Store {
	return &Store{
		wpdb:  wpdb,
		hooks: h,
		cache: make(map[string]string),
		miss:  make(map[string]bool),
	}
}

// LoadAutoload populates the in-memory cache with all autoloaded wp_options (matching wp_load_alloptions).
func (s *Store) LoadAutoload(ctx context.Context) error {
	table := s.wpdb.MustTable("options")
	rows, err := s.wpdb.GetResults(ctx,
		"SELECT option_name, option_value FROM `"+table+"` WHERE autoload IN ('yes', 'on', 'auto', 'auto-on')")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		name := fmt.Sprint(r["option_name"])
		val := fmt.Sprint(r["option_value"])
		s.cache[name] = val
		delete(s.miss, name)
	}
	s.snap = nil
	s.version.Add(1)
	return nil
}

// Version returns a monotonically increasing mutation counter for zero-overhead sandbox delta sync.
func (s *Store) Version() uint64 {
	return s.version.Load()
}

// Snapshot returns an immutable cached copy of raw options for zero-allocation pre-seeding into SliceVM.
func (s *Store) Snapshot() map[string]string {
	curVer := s.version.Load()
	s.mu.RLock()
	if s.snap != nil && s.snapVer == curVer {
		out := s.snap
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	curVer = s.version.Load()
	if s.snap != nil && s.snapVer == curVer {
		return s.snap
	}
	out := make(map[string]string, len(s.cache))
	for k, v := range s.cache {
		out[k] = v
	}
	s.snap = out
	s.snapVer = curVer
	return out
}

// Get mimics WordPress's get_option($option, $default).
func (s *Store) Get(ctx context.Context, name string, defaultVal any) (any, error) {
	if s.hooks != nil {
		pre, err := s.hooks.ApplyFilters(ctx, "pre_option_"+name, false, name, defaultVal)
		if err != nil {
			return nil, err
		}
		if b, isBool := pre.(bool); !isBool || b {
			return pre, nil
		}
	}

	s.mu.RLock()
	raw, ok := s.cache[name]
	knownMiss := s.miss[name]
	s.mu.RUnlock()

	if !ok && !knownMiss {
		table := s.wpdb.MustTable("options")
		v, err := s.wpdb.GetVar(ctx, "SELECT option_value FROM `"+table+"` WHERE option_name = ? LIMIT 1", name)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		if v == nil {
			s.miss[name] = true
			s.mu.Unlock()
			return s.applyDefaultFilter(ctx, name, defaultVal)
		}
		raw = fmt.Sprint(v)
		s.cache[name] = raw
		s.mu.Unlock()
	} else if knownMiss {
		return s.applyDefaultFilter(ctx, name, defaultVal)
	}

	decoded := phpser.MaybeUnserialize(raw)
	if s.hooks != nil {
		var err error
		decoded, err = s.hooks.ApplyFilters(ctx, "option_"+name, decoded, name)
		if err != nil {
			return nil, err
		}
	}
	return decoded, nil
}

func (s *Store) applyDefaultFilter(ctx context.Context, name string, defaultVal any) (any, error) {
	if s.hooks != nil {
		return s.hooks.ApplyFilters(ctx, "default_option_"+name, defaultVal, name, defaultVal != false)
	}
	return defaultVal, nil
}

// GetString is a typed convenience wrapper around Get.
func (s *Store) GetString(ctx context.Context, name, fallback string) string {
	v, err := s.Get(ctx, name, fallback)
	if err != nil || v == nil {
		return fallback
	}
	return fmt.Sprint(v)
}

// Add mimics WordPress's add_option($option, $value, '', $autoload).
// Returns (false, nil) if the option already exists; otherwise inserts and fires add_option hooks.
func (s *Store) Add(ctx context.Context, name string, value any, autoload string) (bool, error) {
	if name == "" {
		return false, nil
	}
	table := s.wpdb.MustTable("options")
	existing, err := s.wpdb.GetVar(ctx, "SELECT option_id FROM `"+table+"` WHERE option_name = ? LIMIT 1", name)
	if err != nil {
		return false, err
	}
	if existing != nil {
		return false, nil
	}
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return false, err
	}
	if autoload == "" || autoload == "true" || autoload == "1" {
		autoload = "yes"
	} else if autoload == "false" || autoload == "0" {
		autoload = "no"
	}
	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "add_option", name, value)
	}
	if _, err := s.wpdb.Insert(ctx, table, map[string]any{
		"option_name":  name,
		"option_value": raw,
		"autoload":     autoload,
	}); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.cache[name] = raw
	delete(s.miss, name)
	if !isTransientOption(name) {
		s.snap = nil
		s.version.Add(1)
	}
	s.mu.Unlock()

	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "add_option_"+name, name, value)
		_ = s.hooks.DoAction(ctx, "added_option", name, value)
	}
	return true, nil
}

// Update mimics WordPress's update_option($option, $value).
func (s *Store) Update(ctx context.Context, name string, value any) error {
	_, err := s.UpdateChanged(ctx, name, value)
	return err
}

// UpdateChanged mimics WordPress's update_option($option, $value), returning (false, nil) when the value is unchanged.
func (s *Store) UpdateChanged(ctx context.Context, name string, value any) (bool, error) {
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return false, err
	}
	// Canonical WordPress short-circuit: skip DB SELECT/UPDATE and version bump when value is unchanged!
	s.mu.RLock()
	if cachedRaw, ok := s.cache[name]; ok && cachedRaw == raw {
		s.mu.RUnlock()
		return false, nil
	}
	s.mu.RUnlock()

	table := s.wpdb.MustTable("options")
	row, err := s.wpdb.GetRow(ctx, "SELECT option_id, option_value FROM `"+table+"` WHERE option_name = ? LIMIT 1", name)
	if err != nil {
		return false, err
	}
	if row == nil {
		al := "yes"
		if isTransientOption(name) {
			al = "no"
		}
		return s.Add(ctx, name, value, al)
	}
	oldRaw := fmt.Sprint(row["option_value"])
	if oldRaw == raw {
		s.mu.Lock()
		s.cache[name] = raw
		delete(s.miss, name)
		s.mu.Unlock()
		return false, nil
	}
	oldVal := phpser.MaybeUnserialize(oldRaw)
	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "update_option", name, oldVal, value)
	}
	if _, err := s.wpdb.Update(ctx, table, map[string]any{"option_value": raw}, map[string]any{"option_name": name}); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.cache[name] = raw
	delete(s.miss, name)
	if !isTransientOption(name) {
		s.snap = nil
		s.version.Add(1)
	}
	s.mu.Unlock()

	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "update_option_"+name, oldVal, value, name)
		_ = s.hooks.DoAction(ctx, "updated_option", name, oldVal, value)
	}
	return true, nil
}

// Delete mimics delete_option($option).
func (s *Store) Delete(ctx context.Context, name string) error {
	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "delete_option", name)
	}
	table := s.wpdb.MustTable("options")
	_, err := s.wpdb.Delete(ctx, table, map[string]any{"option_name": name})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.cache, name)
	s.miss[name] = true
	if !isTransientOption(name) {
		s.snap = nil
		s.version.Add(1)
	}
	s.mu.Unlock()

	if s.hooks != nil {
		_ = s.hooks.DoAction(ctx, "deleted_option", name)
	}
	return nil
}

// GetTransient mimics get_transient($transient).
func (s *Store) GetTransient(ctx context.Context, key string) (any, bool, error) {
	timeoutRaw, err := s.Get(ctx, "_transient_timeout_"+key, nil)
	if err != nil {
		return nil, false, err
	}
	if timeoutRaw != nil {
		if ts, err := strconv.ParseInt(fmt.Sprint(timeoutRaw), 10, 64); err == nil && ts > 0 && ts < time.Now().Unix() {
			_ = s.Delete(ctx, "_transient_"+key)
			_ = s.Delete(ctx, "_transient_timeout_"+key)
			return nil, false, nil
		}
	}
	val, err := s.Get(ctx, "_transient_"+key, nil)
	if err != nil || val == nil {
		return nil, false, err
	}
	return val, true, nil
}

// SetTransient mimics set_transient($transient, $value, $expiration).
func (s *Store) SetTransient(ctx context.Context, key string, value any, expirationSeconds int64) error {
	if expirationSeconds > 0 {
		if err := s.Update(ctx, "_transient_timeout_"+key, time.Now().Unix()+expirationSeconds); err != nil {
			return err
		}
	}
	return s.Update(ctx, "_transient_"+key, value)
}
