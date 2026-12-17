package db

import (
	"context"
	"fmt"
	"strings"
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

func TestWPDBSQLiteMySQLNormalization(t *testing.T) {
	ctx := context.Background()
	w, err := Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer w.Close()

	// Create a minimal session-like table to test MySQL-dialect upsert, INSERT IGNORE, FOR UPDATE, and UPDATE JOIN.
	_, err = w.Exec(ctx, `CREATE TABLE wp_test_sessions (
		session_id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_key TEXT UNIQUE NOT NULL,
		session_value TEXT NOT NULL,
		claim_id INTEGER DEFAULT 0
	)`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}

	// 1. INSERT INTO ... ON DUPLICATE KEY UPDATE -> INSERT OR REPLACE INTO
	upsertSQL := "INSERT INTO wp_test_sessions (`session_key`, `session_value`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `session_value` = VALUES(`session_value`)"
	if _, err := w.Exec(ctx, upsertSQL, "sess_abc", "cart_v1"); err != nil {
		t.Fatalf("first upsert failed: %v", err)
	}
	if _, err := w.Exec(ctx, upsertSQL, "sess_abc", "cart_v2"); err != nil {
		t.Fatalf("second upsert failed: %v", err)
	}
	got, err := w.GetVar(ctx, "SELECT session_value FROM wp_test_sessions WHERE session_key = ?", "sess_abc")
	if err != nil || got != "cart_v2" {
		t.Fatalf("expected upserted value cart_v2, got %v (err=%v)", got, err)
	}

	// 2. INSERT IGNORE INTO -> INSERT OR IGNORE INTO
	if _, err := w.Exec(ctx, "INSERT IGNORE INTO wp_test_sessions (`session_key`, `session_value`) VALUES (?, ?)", "sess_abc", "ignored"); err != nil {
		t.Fatalf("INSERT IGNORE failed: %v", err)
	}
	got, _ = w.GetVar(ctx, "SELECT session_value FROM wp_test_sessions WHERE session_key = ?", "sess_abc")
	if got != "cart_v2" {
		t.Fatalf("INSERT IGNORE overwrote existing row: got %v", got)
	}

	// 3. SELECT ... FOR UPDATE SKIP LOCKED -> stripped cleanly on SQLite
	col, err := w.GetCol(ctx, "SELECT session_key FROM wp_test_sessions WHERE claim_id = 0 LIMIT 5 FOR UPDATE SKIP LOCKED")
	if err != nil || len(col) != 1 || col[0] != "sess_abc" {
		t.Fatalf("FOR UPDATE SKIP LOCKED failed: col=%v err=%v", col, err)
	}

	// 4. UPDATE t1 JOIN (SELECT ...) t2 ON t1.id = t2.id SET ... -> UPDATE ... SET ... WHERE id IN (SELECT ...)
	updJoin := "UPDATE wp_test_sessions t1 JOIN ( SELECT session_id FROM wp_test_sessions WHERE claim_id = 0 LIMIT 5 FOR UPDATE SKIP LOCKED ) t2 ON t1.session_id = t2.session_id SET claim_id = 99"
	if _, err := w.Exec(ctx, updJoin); err != nil {
		t.Fatalf("UPDATE JOIN normalization failed: %v", err)
	}
	claim, err := w.GetVar(ctx, "SELECT claim_id FROM wp_test_sessions WHERE session_key = ?", "sess_abc")
	if err != nil || claim != int64(99) {
		t.Fatalf("expected claim_id=99 after UPDATE JOIN, got %v (err=%v)", claim, err)
	}

	// 5. Inline `auto_increment primary key` in DBDelta + SHOW TABLES LIKE + ALTER TABLE ADD INDEX
	inlineDDL := "CREATE TABLE `wp_e_events` (\n\tid bigint(20) unsigned auto_increment primary key,\n\tevent_data text null,\n\tcreated_at datetime not null\n) DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_520_ci;"
	if msgs, err := w.DBDelta(ctx, []string{inlineDDL}, true); err != nil {
		t.Fatalf("DBDelta inline PK failed: %v (%v)", err, msgs)
	}
	foundTbl, err := w.GetVar(ctx, `SHOW TABLES LIKE 'wp\_e\_events'`)
	if err != nil || foundTbl != "wp_e_events" {
		t.Fatalf("SHOW TABLES LIKE literal failed: got %v err=%v", foundTbl, err)
	}
	foundParam, err := w.GetVar(ctx, `SHOW TABLES LIKE ?`, `wp\_e\_events`)
	if err != nil || foundParam != "wp_e_events" {
		t.Fatalf("SHOW TABLES LIKE parameterized failed: got %v err=%v", foundParam, err)
	}
	if _, err := w.Exec(ctx, "ALTER TABLE wp_e_events\n\tADD INDEX `created_at_index` (`created_at`)"); err != nil {
		t.Fatalf("ALTER TABLE ADD INDEX failed: %v", err)
	}

	// 6. Action Scheduler table DDL (tinyint unsigned NOT NULL -> INTEGER NOT NULL) + alias-prefixed UPDATE JOIN
	asDDL := "CREATE TABLE wp_actionscheduler_actions (\n\taction_id bigint(20) unsigned NOT NULL auto_increment,\n\tpriority tinyint unsigned NOT NULL default '10',\n\tclaim_id bigint(20) unsigned NOT NULL default '0',\n\tPRIMARY KEY (action_id)\n) DEFAULT CHARACTER SET utf8mb4;"
	if msgs, err := w.DBDelta(ctx, []string{asDDL}, true); err != nil {
		t.Fatalf("ActionScheduler DBDelta failed: %v (%v)", err, msgs)
	}
	ddlSQL, _ := w.GetVar(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='wp_actionscheduler_actions'")
	if strings.Contains(fmt.Sprint(ddlSQL), "INTEGERNOT") {
		t.Fatalf("tinyint unsigned NOT NULL glued into INTEGERNOT: %v", ddlSQL)
	}
	if _, err := w.Exec(ctx, "INSERT INTO wp_actionscheduler_actions (priority, claim_id) VALUES (10, 0)"); err != nil {
		t.Fatalf("insert action row: %v", err)
	}
	asClaim := "UPDATE wp_actionscheduler_actions AS t1 INNER JOIN ( SELECT action_id FROM wp_actionscheduler_actions WHERE claim_id = 0 ORDER BY priority ASC LIMIT 25 FOR UPDATE SKIP LOCKED ) AS t2 ON t1.action_id = t2.action_id SET t1.claim_id = 7;"
	if _, err := w.Exec(ctx, asClaim); err != nil {
		t.Fatalf("ActionScheduler alias UPDATE JOIN failed: %v", err)
	}
	gotClaim, err := w.GetVar(ctx, "SELECT claim_id FROM wp_actionscheduler_actions WHERE action_id = 1")
	if err != nil || gotClaim != int64(7) {
		t.Fatalf("expected claim_id=7, got %v (err=%v)", gotClaim, err)
	}

	// 7. MySQL UPDATE ... ORDER BY ... LIMIT and DELETE ... ORDER BY ... LIMIT (ActionScheduler_wpPostStore)
	if _, err := w.Exec(ctx, "INSERT INTO wp_actionscheduler_actions (priority, claim_id) VALUES (5, 0), (1, 0)"); err != nil {
		t.Fatalf("insert extra action rows: %v", err)
	}
	if _, err := w.Exec(ctx, "UPDATE wp_actionscheduler_actions SET claim_id = 42 WHERE claim_id = 0 ORDER BY priority ASC, action_id ASC LIMIT 1"); err != nil {
		t.Fatalf("UPDATE ORDER BY LIMIT failed: %v", err)
	}
	claimedPrio, err := w.GetVar(ctx, "SELECT priority FROM wp_actionscheduler_actions WHERE claim_id = 42")
	if err != nil || claimedPrio != int64(1) {
		t.Fatalf("expected lowest-priority row (1) claimed by UPDATE ORDER BY LIMIT, got %v (err=%v)", claimedPrio, err)
	}
	if _, err := w.Exec(ctx, "DELETE FROM wp_actionscheduler_actions WHERE claim_id = 42 ORDER BY action_id ASC LIMIT 1"); err != nil {
		t.Fatalf("DELETE ORDER BY LIMIT failed: %v", err)
	}
	rem42, _ := w.GetVar(ctx, "SELECT COUNT(*) FROM wp_actionscheduler_actions WHERE claim_id = 42")
	if rem42 != int64(0) {
		t.Fatalf("expected 0 rows after DELETE ORDER BY LIMIT, got %v", rem42)
	}
}
