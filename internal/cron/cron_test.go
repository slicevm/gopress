package cron

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/options"
)

func TestCronScheduleRunRescheduleAndUnschedule(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatal(err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatal(err)
	}

	h := hooks.New()
	opts := options.NewStore(wpdb, h)
	runner := NewRunner(opts, h)

	var recurringHits atomic.Int32
	var singleHits atomic.Int32
	h.AddAction("gp_test_hourly", "test", 10, func(_ context.Context, _ ...any) error {
		recurringHits.Add(1)
		return nil
	})
	h.AddAction("gp_test_once", "test", 10, func(_ context.Context, _ ...any) error {
		singleHits.Add(1)
		return nil
	})

	now := time.Now()
	if err := runner.ScheduleEvent(ctx, now.Unix()-5, "hourly", "gp_test_hourly"); err != nil {
		t.Fatal(err)
	}
	if err := runner.ScheduleSingleEvent(ctx, now.Unix()-1, "gp_test_once"); err != nil {
		t.Fatal(err)
	}

	if runner.NextScheduled("gp_test_hourly") == 0 {
		t.Fatal("expected hourly event to be scheduled")
	}

	ran := runner.RunDue(ctx, now)
	if ran != 2 || recurringHits.Load() != 1 || singleHits.Load() != 1 {
		t.Fatalf("expected 2 due jobs executed, got ran=%d recurring=%d single=%d", ran, recurringHits.Load(), singleHits.Load())
	}

	// Single event should be removed; hourly event should be rescheduled ~1 hour ahead
	if runner.NextScheduled("gp_test_once") != 0 {
		t.Fatal("expected single event to be removed after running")
	}
	nextHourly := runner.NextScheduled("gp_test_hourly")
	if nextHourly < now.Unix()+3500 {
		t.Fatalf("expected hourly event rescheduled +3600s, got %d", nextHourly)
	}

	if !runner.UnscheduleEvent(ctx, "gp_test_hourly") {
		t.Fatal("expected unschedule to succeed")
	}
	if runner.NextScheduled("gp_test_hourly") != 0 {
		t.Fatal("expected unscheduled event to be gone")
	}
}
