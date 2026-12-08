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
