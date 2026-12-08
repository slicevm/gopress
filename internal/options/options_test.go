package options

import (
	"context"
	"testing"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/phpser"
)

func TestOptionsLifecycleAndTransients(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}

	reg := hooks.New()
	store := NewStore(wpdb, reg)

	if err := store.Update(ctx, "active_plugins", []string{"hello.php", "akismet/akismet.php"}); err != nil {
		t.Fatalf("update active_plugins: %v", err)
	}
	if err := store.LoadAutoload(ctx); err != nil {
		t.Fatalf("autoload: %v", err)
	}

	got, err := store.Get(ctx, "active_plugins", nil)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	om, ok := got.(*phpser.OrderedMap)
	if !ok || len(om.Entries) != 2 {
		t.Fatalf("expected 2 active plugins, got %#v", got)
	}

	// Filter hook overrides option value
	reg.AddFilter("option_blogname", "suffix", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		return v.(string) + "!", nil
	})
	_ = store.Update(ctx, "blogname", "GoPress")
	if s := store.GetString(ctx, "blogname", ""); s != "GoPress!" {
		t.Fatalf("expected filtered blogname GoPress!, got %q", s)
	}

	// Transients
	if err := store.SetTransient(ctx, "greeting", "hi", 60); err != nil {
		t.Fatalf("set transient: %v", err)
	}
	val, found, err := store.GetTransient(ctx, "greeting")
	if err != nil || !found || val != "hi" {
		t.Fatalf("unexpected transient: val=%v found=%v err=%v", val, found, err)
	}
}

func TestAddOptionAndOptionLifecycleHooks(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}

	reg := hooks.New()
	store := NewStore(wpdb, reg)

	var events []string
	reg.AddAction("add_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "add_option:"+args[0].(string))
		return nil
	})
	reg.AddAction("added_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "added_option:"+args[0].(string))
		return nil
	})
	reg.AddAction("update_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "update_option:"+args[0].(string))
		return nil
	})
	reg.AddAction("updated_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "updated_option:"+args[0].(string))
		return nil
	})
	reg.AddAction("delete_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "delete_option:"+args[0].(string))
		return nil
	})
	reg.AddAction("deleted_option", "t", 10, func(_ context.Context, args ...any) error {
		events = append(events, "deleted_option:"+args[0].(string))
		return nil
	})
	reg.AddFilter("default_option_missing_key", "t", 10, func(_ context.Context, _ any, _ ...any) (any, error) {
		return "filtered-default", nil
	})

	// default_option_{name} fires on missing key
	if got, err := store.Get(ctx, "missing_key", "raw-default"); err != nil || got != "filtered-default" {
		t.Fatalf("expected filtered-default, got %v (err=%v)", got, err)
	}

	// add_option inserts once and refuses to overwrite existing key
	added, err := store.Add(ctx, "my_flag", "first", "yes")
	if err != nil || !added {
		t.Fatalf("first Add expected true, got %v (err=%v)", added, err)
	}
	addedAgain, err := store.Add(ctx, "my_flag", "second", "yes")
	if err != nil || addedAgain {
		t.Fatalf("second Add expected false, got %v (err=%v)", addedAgain, err)
	}
	if got := store.GetString(ctx, "my_flag", ""); got != "first" {
		t.Fatalf("Add overwrote existing option: got %q", got)
	}

	// update_option fires update_option + updated_option
	if err := store.Update(ctx, "my_flag", "updated"); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if err := store.Delete(ctx, "my_flag"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	want := []string{
		"add_option:my_flag",
		"added_option:my_flag",
		"update_option:my_flag",
		"updated_option:my_flag",
		"delete_option:my_flag",
		"deleted_option:my_flag",
	}
	if len(events) != len(want) {
		t.Fatalf("events mismatch:\nwant=%v\ngot =%v", want, events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event[%d] want %q got %q", i, want[i], events[i])
		}
	}
}
