package hooks

import (
	"context"
	"sort"
	"sync"
	"time"
)

// FilterFunc is a native Go WordPress filter/action callback.
type FilterFunc func(ctx context.Context, value any, args ...any) (any, error)

// ExternalDispatcher dispatches a hook callback registered by an isolated runtime (SliceVM).
type ExternalDispatcher interface {
	InvokeHook(ctx context.Context, hookName string, callbackID string, value any, args []any) (any, error)
}

// TraceEvent records a hook execution for lifecycle observability and the showcase waterfall.
type TraceEvent struct {
	Hook       string  `json:"hook"`
	Kind       string  `json:"kind"`   // "action" or "filter"
	Source     string  `json:"source"` // "go" or "slicevm:<plugin>"
	Label      string  `json:"label"`
	Priority   int     `json:"priority"`
	DurationMs float64 `json:"duration_ms"`
}

type callbackEntry struct {
	id           string
	priority     int
	order        uint64
	source       string
	fn           FilterFunc
	externalID   string
	acceptedArgs int
}

// Registry implements WordPress's prioritized action/filter hook system.
type Registry struct {
	mu         sync.RWMutex
	hooks      map[string][]callbackEntry
	didAction  map[string]int
	stack      []string
	nextOrder  uint64
	dispatcher ExternalDispatcher
	traces     []TraceEvent
	traceOn    bool
}

// New creates a fresh hook registry.
func New() *Registry {
	return &Registry{
		hooks:     make(map[string][]callbackEntry),
		didAction: make(map[string]int),
	}
}

// SetDispatcher connects an external SliceVM hook dispatcher.
func (r *Registry) SetDispatcher(d ExternalDispatcher) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dispatcher = d
}

// EnableTrace enables or disables execution trace collection.
func (r *Registry) EnableTrace(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.traceOn = enabled
}

// Traces returns a copy of collected hook trace events.
func (r *Registry) Traces() []TraceEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]TraceEvent, len(r.traces))
	copy(out, r.traces)
	return out
}

// Clone creates a per-request copy of the registry so request-scoped hooks never mutate global state.
func (r *Registry) Clone() *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c := &Registry{
		hooks:      make(map[string][]callbackEntry, len(r.hooks)),
		didAction:  make(map[string]int, len(r.didAction)),
		nextOrder:  r.nextOrder,
		dispatcher: r.dispatcher,
		traceOn:    r.traceOn,
	}
	for k, list := range r.hooks {
		cp := make([]callbackEntry, len(list))
		copy(cp, list)
		c.hooks[k] = cp
	}
	for k, v := range r.didAction {
		c.didAction[k] = v
	}
	return c
}

// AddFilter registers a native Go filter callback.
func (r *Registry) AddFilter(tag, id string, priority int, fn FilterFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextOrder++
	r.hooks[tag] = append(r.hooks[tag], callbackEntry{
		id:       id,
		priority: priority,
		order:    r.nextOrder,
		source:   "go",
		fn:       fn,
	})
}

// AddAction registers a native Go action callback.
func (r *Registry) AddAction(tag, id string, priority int, fn func(ctx context.Context, args ...any) error) {
	r.AddFilter(tag, id, priority, func(ctx context.Context, value any, args ...any) (any, error) {
		all := make([]any, 0, 1+len(args))
		if value != nil || len(args) > 0 {
			all = append(all, value)
			all = append(all, args...)
		}
		return nil, fn(ctx, all...)
	})
}

// AddExternalFilter registers a callback living inside a SliceVM plugin/theme isolate.
func (r *Registry) AddExternalFilter(tag, source, callbackID string, priority, acceptedArgs int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextOrder++
	r.hooks[tag] = append(r.hooks[tag], callbackEntry{
		id:           callbackID,
		priority:     priority,
		order:        r.nextOrder,
		source:       source,
		externalID:   callbackID,
		acceptedArgs: acceptedArgs,
	})
}

// RemoveFilter removes matching callback id at the specified priority.
func (r *Registry) RemoveFilter(tag, id string, priority int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := r.hooks[tag]
	for i, e := range entries {
		if e.id == id && e.priority == priority {
			r.hooks[tag] = append(entries[:i], entries[i+1:]...)
			return true
		}
	}
	return false
}

// HasFilter reports whether any callbacks are registered on tag.
func (r *Registry) HasFilter(tag string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.hooks[tag]) > 0
}

// HasExternalFilter reports whether any SliceVM callbacks subscribe to tag (enables zero-IPC short-circuiting).
func (r *Registry) HasExternalFilter(tag string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, e := range r.hooks[tag] {
		if e.externalID != "" {
			return true
		}
	}
	return false
}

// DidAction returns how many times an action has been fired.
func (r *Registry) DidAction(tag string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.didAction[tag]
}

// CurrentFilter returns the name of the currently executing hook, or "".
func (r *Registry) CurrentFilter() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.stack) == 0 {
		return ""
	}
	return r.stack[len(r.stack)-1]
}

// DoingFilter reports whether tag (or any hook if tag=="") is currently running.
func (r *Registry) DoingFilter(tag string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if tag == "" {
		return len(r.stack) > 0
	}
	for _, s := range r.stack {
		if s == tag {
			return true
		}
	}
	return false
}

// ApplyFilters runs all callbacks attached to tag in priority order, threading value through each.
func (r *Registry) ApplyFilters(ctx context.Context, tag string, value any, args ...any) (any, error) {
	return r.execute(ctx, "filter", tag, value, args)
}

// DoAction runs all callbacks attached to tag in priority order and increments did_action[tag].
func (r *Registry) DoAction(ctx context.Context, tag string, args ...any) error {
	r.mu.Lock()
	r.didAction[tag]++
	r.mu.Unlock()
	var first any
	var rest []any
	if len(args) > 0 {
		first = args[0]
		rest = args[1:]
	}
	_, err := r.execute(ctx, "action", tag, first, rest)
	return err
}

func (r *Registry) execute(ctx context.Context, kind, tag string, value any, args []any) (any, error) {
	r.mu.Lock()
	raw := r.hooks[tag]
	entries := make([]callbackEntry, len(raw))
	copy(entries, raw)
	r.stack = append(r.stack, tag)
	dispatcher := r.dispatcher
	traceOn := r.traceOn
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		if len(r.stack) > 0 {
			r.stack = r.stack[:len(r.stack)-1]
		}
		r.mu.Unlock()
	}()

	if len(entries) == 0 {
		if traceOn && kind == "action" {
			r.appendTrace(TraceEvent{Hook: tag, Kind: kind, Source: "core", Label: "(no listeners)"})
		}
		return value, nil
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].priority != entries[j].priority {
			return entries[i].priority < entries[j].priority
		}
		return entries[i].order < entries[j].order
	})

	cur := value
	// Note: wp_enqueue_scripts intentionally runs sequentially in canonical WordPress registration order
	// (plugins first, then active theme) so CSS/JS cascade order is 100% deterministic across requests!
	canParallel := kind == "action" && (tag == "init" || tag == "shutdown") && dispatcher != nil
	for i := 0; i < len(entries); {
		// Group entries sharing the exact same priority bucket.
		j := i + 1
		if canParallel {
			for j < len(entries) && entries[j].priority == entries[i].priority {
				j++
			}
		}
		bucket := entries[i:j]
		if canParallel && len(bucket) > 1 && allDistinctExternalSources(bucket) {
			var wg sync.WaitGroup
			errs := make([]error, len(bucket))
			for k, ent := range bucket {
				idx := k
				e := ent
				wg.Add(1)
				go func() {
					defer wg.Done()
					start := time.Now()
					_, err := dispatcher.InvokeHook(ctx, tag, e.externalID, nil, args)
					errs[idx] = err
					if traceOn {
						r.appendTrace(TraceEvent{
							Hook:       tag,
							Kind:       kind,
							Source:     e.source,
							Label:      e.id,
							Priority:   e.priority,
							DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
						})
					}
				}()
			}
			wg.Wait()
			for _, err := range errs {
				if err != nil {
					return cur, err
				}
			}
			i = j
			continue
		}

		e := entries[i]
		i++
		start := time.Now()
		var err error
		if e.externalID != "" {
			if dispatcher != nil {
				cur, err = dispatcher.InvokeHook(ctx, tag, e.externalID, cur, args)
			}
		} else if e.fn != nil {
			cur, err = e.fn(ctx, cur, args...)
		}
		if traceOn {
			r.appendTrace(TraceEvent{
				Hook:       tag,
				Kind:       kind,
				Source:     e.source,
				Label:      e.id,
				Priority:   e.priority,
				DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
			})
		}
		if err != nil {
			return cur, err
		}
	}
	return cur, nil
}

func allDistinctExternalSources(bucket []callbackEntry) bool {
	seen := make(map[string]bool, len(bucket))
	for _, e := range bucket {
		if e.externalID == "" || e.source == "" || seen[e.source] {
			return false
		}
		seen[e.source] = true
	}
	return true
}

func (r *Registry) appendTrace(ev TraceEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.traces = append(r.traces, ev)
}
