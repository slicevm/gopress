package auth

import (
	"context"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/options"
)

func TestPasswordVerificationBothFormats(t *testing.T) {
	// 1. WordPress 6.8+ $wp$2y$ round-trip
	hash, err := HashPassword("gopress_admin_pass")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if !CheckPassword("gopress_admin_pass", hash) {
		t.Fatalf("expected WP 6.8 bcrypt hash to verify")
	}
	if CheckPassword("wrong_pass", hash) {
		t.Fatalf("wrong password must not verify")
	}

	// 2. Legacy WordPress phpass ($P$B...) vector
	phpassHash := cryptPhpass("secret123", "$P$B12345678")
	if len(phpassHash) != 34 {
		t.Fatalf("unexpected phpass length: %d (%s)", len(phpassHash), phpassHash)
	}
	if !CheckPassword("secret123", phpassHash) {
		t.Fatalf("expected phpass hash to verify")
	}
	if CheckPassword("secret124", phpassHash) {
		t.Fatalf("wrong phpass password must not verify")
	}
}

func TestNonceAndCookieParity(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	_ = wpdb.InitSQLiteSchema(ctx)

	cfg := config.FromEnv()
	opts := options.NewStore(wpdb, nil)
	svc := NewService(wpdb, opts, cfg)

	now := time.Unix(1770000000, 0)
	nonce := svc.CreateNonce("wpcf7_submit", 1, "tok_abc", now)
	if len(nonce) != 10 {
		t.Fatalf("expected 10-char WP nonce, got %q", nonce)
	}
	if code := svc.VerifyNonce(nonce, "wpcf7_submit", 1, "tok_abc", now); code != 1 {
		t.Fatalf("expected nonce code 1, got %d", code)
	}
	if code := svc.VerifyNonce(nonce, "wpcf7_submit", 1, "tok_abc", now.Add(12*time.Hour)); code != 2 {
		t.Fatalf("expected nonce code 2 in second tick, got %d", code)
	}
	if code := svc.VerifyNonce(nonce, "other_action", 1, "tok_abc", now); code != 0 {
		t.Fatalf("expected mismatched action to fail, got %d", code)
	}

	// Insert user & validate auth cookie
	hash, _ := HashPassword("pass123")
	uid, _ := wpdb.Insert(ctx, "wp_users", map[string]any{
		"user_login":   "admin",
		"user_pass":    hash,
		"display_name": "Admin",
	})
	_, _ = wpdb.Insert(ctx, "wp_usermeta", map[string]any{
		"user_id":    uid,
		"meta_key":   "wp_capabilities",
		"meta_value": `a:1:{s:13:"administrator";b:1;}`,
	})
	u, err := svc.GetUserByLogin(ctx, "admin")
	if err != nil || u == nil || !u.Can("manage_options") {
		t.Fatalf("user load/caps failed: u=%#v err=%v", u, err)
	}
	cookie := svc.GenerateAuthCookie(u, now.Add(time.Hour).Unix(), "sess_1", "logged_in")
	gotUser, tok, ok := svc.ValidateAuthCookie(ctx, cookie, "logged_in", now)
	if !ok || gotUser.ID != u.ID || tok != "sess_1" {
		t.Fatalf("cookie validation failed: ok=%v user=%#v tok=%q", ok, gotUser, tok)
	}
	if _, _, ok := svc.ValidateAuthCookie(ctx, cookie+"tamper", "logged_in", now); ok {
		t.Fatalf("tampered cookie must fail")
	}

	// GetUserBy (id/login/email) + UserMeta CRUD
	if byID, err := svc.GetUserBy(ctx, "id", "1"); err != nil || byID == nil || byID.Login != "admin" {
		t.Fatalf("GetUserBy(id) failed: %#v err=%v", byID, err)
	}
	if err := svc.UpdateUserMeta(ctx, u.ID, "description", "Lead engineer"); err != nil {
		t.Fatalf("UpdateUserMeta: %v", err)
	}
	if got, _ := svc.GetUserMeta(ctx, u.ID, "description", true); got != "Lead engineer" {
		t.Fatalf("GetUserMeta failed: %v", got)
	}
	if ok, err := svc.DeleteUserMeta(ctx, u.ID, "description", ""); err != nil || !ok {
		t.Fatalf("DeleteUserMeta failed: ok=%v err=%v", ok, err)
	}
}
