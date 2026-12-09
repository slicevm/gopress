package cron

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/options"
)

// Standard WordPress cron recurrence intervals (seconds).
var Schedules = map[string]int64{
	"every_minute":    60,
	"five_minutes":    300,
	"fifteen_minutes": 900,
	"hourly":          3600,
	"twicedaily":      43200,
	"daily":           86400,
	"weekly":          604800,
	"monthly":         2592000,
}

// Event represents a scheduled WP-Cron job.
type Event struct {
	ID         string `json:"id"`
	Hook       string `json:"hook"`
	Timestamp  int64  `json:"timestamp"`
	Recurrence string `json:"recurrence,omitempty"` // "", "hourly", "twicedaily", "daily", "weekly"
	Interval   int64  `json:"interval,omitempty"`
	Args       []any  `json:"args,omitempty"`
}

// Stats reports WP-Cron scheduler status.
type Stats struct {
	Running     bool      `json:"running"`
	Scheduled   int       `json:"scheduled"`
	TotalRuns   int64     `json:"total_runs"`
	LastTickAt  time.Time `json:"last_tick_at,omitempty"`
	LastRunHook string    `json:"last_run_hook,omitempty"`
}

// Runner executes WordPress WP-Cron events natively in Go with zero PHP-FPM spawn overhead.
type Runner struct {
	opts  *options.Store
	hooks *hooks.Registry

	mu          sync.RWMutex
	events      map[string]Event // key = id
	hookRunner  func(ctx context.Context, hook string, args ...any) error
	running     bool
	lastTickAt  time.Time
	lastRunHook string
	totalRuns   atomic.Int64
}

// SetHookRunner registers an optional secondary dispatcher (e.g. SliceVM SandboxManager)
// invoked for every due WP-Cron event alongside Go BaseHooks.
func (r *Runner) SetHookRunner(fn func(ctx context.Context, hook string, args ...any) error) {
	r.mu.Lock()
	r.hookRunner = fn
	r.mu.Unlock()
}

// NewRunner constructs a native Go WP-Cron runner backed by wp_options.
func NewRunner(opts *options.Store, h *hooks.Registry) *Runner {
	return &Runner{
		opts:   opts,
		hooks:  h,
		events: make(map[string]Event),
	}
}

func eventID(hook string, args []any) string {
	raw, _ := json.Marshal(args)
	sum := md5.Sum([]byte(hook + ":" + string(raw)))
	return hex.EncodeToString(sum[:8])
}

// Load reads persisted events from wp_options (gopress_cron).
func (r *Runner) Load(ctx context.Context) error {
	raw := r.opts.GetString(ctx, "gopress_cron", "")
	if raw == "" {
		return nil
	}
	var list []Event
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	r.mu.Lock()
	for _, ev := range list {
		if ev.ID == "" {
			ev.ID = eventID(ev.Hook, ev.Args)
		}
		r.events[ev.ID] = ev
	}
	r.mu.Unlock()
	return nil
}

func (r *Runner) persistLocked(ctx context.Context) {
	list := make([]Event, 0, len(r.events))
	for _, ev := range r.events {
		list = append(list, ev)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Timestamp < list[j].Timestamp })
	raw, _ := json.Marshal(list)
	_ = r.opts.Update(ctx, "gopress_cron", string(raw))
}

// ScheduleEvent mimics wp_schedule_event($timestamp, $recurrence, $hook, $args).
func (r *Runner) ScheduleEvent(ctx context.Context, timestamp int64, recurrence, hook string, args ...any) error {
	return r.ScheduleEventWithInterval(ctx, timestamp, recurrence, 0, hook, args...)
}

// ScheduleEventWithInterval supports plugin-defined custom cron_schedules intervals.
func (r *Runner) ScheduleEventWithInterval(ctx context.Context, timestamp int64, recurrence string, customInterval int64, hook string, args ...any) error {
	interval, ok := Schedules[recurrence]
	if !ok {
		if customInterval > 0 {
			interval = customInterval
		} else {
			return fmt.Errorf("cron: unknown recurrence %q", recurrence)
		}
	}
	if hook == "" {
		return fmt.Errorf("cron: hook name is required")
	}
	if timestamp <= 0 {
		timestamp = time.Now().Unix()
	}
	id := eventID(hook, args)
	r.mu.Lock()
	r.events[id] = Event{
		ID:         id,
		Hook:       hook,
		Timestamp:  timestamp,
		Recurrence: recurrence,
		Interval:   interval,
		Args:       args,
	}
	r.persistLocked(ctx)
	r.mu.Unlock()
	return nil
}

// ScheduleSingleEvent mimics wp_schedule_single_event($timestamp, $hook, $args).
func (r *Runner) ScheduleSingleEvent(ctx context.Context, timestamp int64, hook string, args ...any) error {
	if hook == "" {
		return fmt.Errorf("cron: hook name is required")
	}
	if timestamp <= 0 {
		timestamp = time.Now().Unix()
	}
	id := eventID(hook, args)
	r.mu.Lock()
	r.events[id] = Event{
		ID:        id,
		Hook:      hook,
		Timestamp: timestamp,
		Args:      args,
	}
	r.persistLocked(ctx)
	r.mu.Unlock()
	return nil
}

// NextScheduled mimics wp_next_scheduled($hook, $args) — returns unix timestamp or 0 if not scheduled.
func (r *Runner) NextScheduled(hook string, args ...any) int64 {
	id := eventID(hook, args)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if ev, ok := r.events[id]; ok {
		return ev.Timestamp
	}
	// Fallback match by hook name if args omitted
	if len(args) == 0 {
		var earliest int64
		for _, ev := range r.events {
			if ev.Hook == hook && (earliest == 0 || ev.Timestamp < earliest) {
				earliest = ev.Timestamp
			}
		}
		return earliest
	}
	return 0
}

// UnscheduleEvent mimics wp_unschedule_event($timestamp, $hook, $args).
func (r *Runner) UnscheduleEvent(ctx context.Context, hook string, args ...any) bool {
	id := eventID(hook, args)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.events[id]; ok {
		delete(r.events, id)
		r.persistLocked(ctx)
		return true
	}
	return false
}

// UnscheduleHook mimics wp_unschedule_hook($hook) — removes all scheduled events for a hook.
func (r *Runner) UnscheduleHook(ctx context.Context, hook string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for id, ev := range r.events {
		if ev.Hook == hook {
			delete(r.events, id)
			removed++
		}
	}
	if removed > 0 {
		r.persistLocked(ctx)
	}
	return removed
}

// ListEvents returns all scheduled WP-Cron events sorted by next execution time.
func (r *Runner) ListEvents() []Event {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Event, 0, len(r.events))
	for _, ev := range r.events {
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp < out[j].Timestamp })
	return out
}

// RunDue executes all due WP-Cron hooks (timestamp <= now) and reschedules recurring ones.
func (r *Runner) RunDue(ctx context.Context, now time.Time) int {
	nowUnix := now.Unix()
	var due []Event

	r.mu.Lock()
	r.lastTickAt = now
	for id, ev := range r.events {
		if ev.Timestamp <= nowUnix {
			due = append(due, ev)
			if ev.Interval > 0 {
				ev.Timestamp = nowUnix + ev.Interval
				r.events[id] = ev
			} else {
				delete(r.events, id)
			}
		}
	}
	if len(due) > 0 {
		r.persistLocked(ctx)
	}
	r.mu.Unlock()

	r.mu.RLock()
	extraRunner := r.hookRunner
	r.mu.RUnlock()

	for _, ev := range due {
		if err := r.hooks.DoAction(ctx, ev.Hook, ev.Args...); err != nil {
			log.Printf("[gopress:cron] hook %s error: %v", ev.Hook, err)
		}
		if extraRunner != nil {
			if err := extraRunner(ctx, ev.Hook, ev.Args...); err != nil {
				log.Printf("[gopress:cron] sandbox hook %s error: %v", ev.Hook, err)
			}
		}
		r.totalRuns.Add(1)
		r.mu.Lock()
		r.lastRunHook = ev.Hook
		r.mu.Unlock()
	}
	return len(due)
}

// Start launches the background Go WP-Cron ticker loop until ctx is canceled.
func (r *Runner) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	_ = r.Load(ctx)
	r.mu.Lock()
	r.running = true
	r.mu.Unlock()

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				r.mu.Lock()
				r.running = false
				r.mu.Unlock()
				return
			case now := <-ticker.C:
				r.RunDue(ctx, now)
			}
		}
	}()
}

// Stats returns live WP-Cron telemetry.
func (r *Runner) Stats() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return Stats{
		Running:     r.running,
		Scheduled:   len(r.events),
		TotalRuns:   r.totalRuns.Load(),
		LastTickAt:  r.lastTickAt,
		LastRunHook: r.lastRunHook,
	}
}

// ServeWPCron handles WordPress-standard GET/POST /wp-cron.php triggers.
func (r *Runner) ServeWPCron(w http.ResponseWriter, req *http.Request) {
	executed := r.RunDue(req.Context(), time.Now())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"executed": executed,
		"stats":    r.Stats(),
	})
}
