package db

import (
	"context"
	"testing"
)

func TestWPDBPrepareAndSQLiteCRUD(t *testing.T) {
	ctx := context.Background()
	w, err := Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer w.Close()

	if err := w.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("init schema: %v", err)
	}

	// Verify parameterized prepare() prevents SQL injection
	q, args, err := w.Prepare("SELECT * FROM %i WHERE post_title = %s AND ID = %d AND post_status != '%%draft%%'",
		"wp_posts", "'; DROP TABLE wp_posts; --", 42)
	if err != nil {
		t.Fatalf("prepare failed: %v", err)
	}
	wantQ := "SELECT * FROM `wp_posts` WHERE post_title = ? AND ID = ? AND post_status != '%draft%'"
	if q != wantQ {
		t.Fatalf("unexpected query:\nwant: %s\ngot:  %s", wantQ, q)
	}
	if len(args) != 2 || args[0] != "'; DROP TABLE wp_posts; --" || args[1] != int64(42) {
		t.Fatalf("unexpected args: %#v", args)
	}

	// Verify %i rejects SQL injection identifiers
	if _, _, err := w.Prepare("SELECT * FROM %i", "wp_posts; DROP TABLE wp_users"); err == nil {
		t.Fatalf("expected error on malicious %%i identifier")
	}

	// CRUD test
	id, err := w.Insert(ctx, "wp_options", map[string]any{
		"option_name":  "blogname",
		"option_value": "GoPress Test",
		"autoload":     "yes",
	})
	if err != nil || id <= 0 {
		t.Fatalf("insert failed: id=%d err=%v", id, err)
	}
	val, err := w.GetVar(ctx, "SELECT option_value FROM wp_options WHERE option_name = ?", "blogname")
	if err != nil || val != "GoPress Test" {
		t.Fatalf("getvar failed: val=%v err=%v", val, err)
	}
	affected, err := w.Update(ctx, "wp_options", map[string]any{"option_value": "Updated"}, map[string]any{"option_name": "blogname"})
	if err != nil || affected != 1 {
		t.Fatalf("update failed: affected=%d err=%v", affected, err)
	}
	affected, err = w.Delete(ctx, "wp_options", map[string]any{"option_name": "blogname"})
	if err != nil || affected != 1 {
		t.Fatalf("delete failed: affected=%d err=%v", affected, err)
	}
}
