package db

import (
	"context"
	"strings"
	"testing"
)

func TestDBDeltaReplaceAndTransactions(t *testing.T) {
	ctx := context.Background()
	w, err := Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer w.Close()

	// 1. dbDelta creates multiple WordPress-style tables with MySQL syntax (AUTO_INCREMENT, KEY, UNIQUE KEY, CHARSET)
	ddl := `
CREATE TABLE wp_custom_sessions (
  session_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  session_key char(32) NOT NULL,
  session_value longtext NOT NULL,
  session_expiry BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY  (session_id),
  UNIQUE KEY session_key (session_key)
) DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;
CREATE TABLE wp_custom_items (
  item_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  item_name varchar(200) NOT NULL DEFAULT '',
  PRIMARY KEY  (item_id),
  KEY item_name (item_name(191))
) DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;
`
	msgs, err := w.DBDelta(ctx, []string{ddl}, true)
	if err != nil {
		t.Fatalf("dbDelta create: %v", err)
	}
	if !strings.Contains(msgs["wp_custom_sessions"], "Created table") {
		t.Fatalf("expected Created table for wp_custom_sessions, got %v", msgs)
	}
	if !strings.Contains(msgs["wp_custom_items"], "Created table") {
		t.Fatalf("expected Created table for wp_custom_items, got %v", msgs)
	}

	// 2. dbDelta migration adds a missing column to an existing table cleanly
	ddlV2 := `
CREATE TABLE wp_custom_items (
  item_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  item_name varchar(200) NOT NULL DEFAULT '',
  item_sku varchar(64) NOT NULL DEFAULT '',
  PRIMARY KEY  (item_id)
);
`
	msgs2, err := w.DBDelta(ctx, []string{ddlV2}, true)
	if err != nil {
		t.Fatalf("dbDelta alter: %v", err)
	}
	if !strings.Contains(msgs2["wp_custom_items.item_sku"], "Added column") {
		t.Fatalf("expected Added column wp_custom_items.item_sku, got %v", msgs2)
	}

	// 3. WPDB.Replace (REPLACE INTO) upserts by unique key
	if _, _, err := w.Replace(ctx, "wp_custom_sessions", map[string]any{
		"session_key":    "sess_abc",
		"session_value":  "v1",
		"session_expiry": 1000,
	}); err != nil {
		t.Fatalf("replace v1: %v", err)
	}
	if _, _, err := w.Replace(ctx, "wp_custom_sessions", map[string]any{
		"session_key":    "sess_abc",
		"session_value":  "v2",
		"session_expiry": 2000,
	}); err != nil {
		t.Fatalf("replace v2: %v", err)
	}
	val, err := w.GetVar(ctx, "SELECT session_value FROM wp_custom_sessions WHERE session_key = ?", "sess_abc")
	if err != nil || val != "v2" {
		t.Fatalf("expected replaced session_value=v2, got %v (err=%v)", val, err)
	}

	// 4. Scoped Transactions: Rollback reverts, Commit persists
	txCtx := WithTxScope(ctx, "req_tx_1")
	if err := w.BeginTxScope(txCtx, "req_tx_1"); err != nil {
		t.Fatalf("begin tx 1: %v", err)
	}
	if _, err := w.Insert(txCtx, "wp_custom_items", map[string]any{"item_name": "RolledBack", "item_sku": "RB1"}); err != nil {
		t.Fatalf("insert in tx 1: %v", err)
	}
	if err := w.RollbackTxScope("req_tx_1"); err != nil {
		t.Fatalf("rollback tx 1: %v", err)
	}
	cnt, _ := w.GetVar(ctx, "SELECT COUNT(*) FROM wp_custom_items")
	if cnt != int64(0) {
		t.Fatalf("expected 0 rows after rollback, got %v", cnt)
	}

	txCtx2 := WithTxScope(ctx, "req_tx_2")
	if err := w.BeginTxScope(txCtx2, "req_tx_2"); err != nil {
		t.Fatalf("begin tx 2: %v", err)
	}
	if _, err := w.Insert(txCtx2, "wp_custom_items", map[string]any{"item_name": "Committed", "item_sku": "OK1"}); err != nil {
		t.Fatalf("insert in tx 2: %v", err)
	}
	if err := w.CommitTxScope("req_tx_2"); err != nil {
		t.Fatalf("commit tx 2: %v", err)
	}
	gotSKU, _ := w.GetVar(ctx, "SELECT item_sku FROM wp_custom_items WHERE item_name = ?", "Committed")
	if gotSKU != "OK1" {
		t.Fatalf("expected committed item_sku=OK1, got %v", gotSKU)
	}
}
