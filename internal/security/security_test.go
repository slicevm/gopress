package security

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()

	tests := []struct {
		name    string
		rel     string
		wantErr error
	}{
		{"valid nested", "themes/twentytwentyone/single.php", nil},
		{"valid leading slash stripped", "/templates/index.html", nil},
		{"traversal dotdot", "../../etc/passwd", ErrPathTraversal},
		{"traversal mid-path", "themes/../../../windows/win.ini", ErrPathTraversal},
		{"windows backslash traversal", `..\..\secret.txt`, ErrPathTraversal},
		{"drive letter injection", `C:\Windows\System32\cmd.exe`, ErrPathTraversal},
		{"null byte injection", "index.php\x00.png", ErrNullByte},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SafeJoin(root, tc.rel)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v (path=%q)", tc.wantErr, err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			absRoot, _ := filepath.Abs(root)
			if relBack, err := filepath.Rel(absRoot, got); err != nil || relBack == ".." {
				t.Fatalf("resolved path %q escaped %q", got, absRoot)
			}
		})
	}
}

func TestValidateSQLIdentifier(t *testing.T) {
	valid := []string{"wp_posts", "ID", "post_title", "_meta_1"}
	for _, v := range valid {
		if err := ValidateSQLIdentifier(v); err != nil {
			t.Errorf("expected %q valid, got %v", v, err)
		}
	}
	invalid := []string{"", "1bad", "wp_posts; DROP TABLE wp_users--", "a b", "wp-posts", "wp.posts"}
	for _, inv := range invalid {
		if err := ValidateSQLIdentifier(inv); err == nil {
			t.Errorf("expected %q invalid, got nil", inv)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	strict := OutboundPolicy{
		AllowPrivateNetworks: false,
		AllowedHosts:         []string{"*.akismet.com", "api.wordpress.org"},
	}

	cases := []struct {
		url     string
		policy  OutboundPolicy
		wantErr error
	}{
		{"https://rest.akismet.com/1.1/comment-check", strict, nil},
		{"https://api.wordpress.org/core/version-check/1.7/", strict, nil},
		{"https://evil.example.com/exfil", strict, ErrHostNotAllowed},
		{"http://127.0.0.1:8080/admin", strict, ErrSSRFBlocked},
		{"http://169.254.169.254/latest/meta-data/", strict, ErrSSRFBlocked},
		{"http://10.0.0.5/internal", strict, ErrSSRFBlocked},
		{"http://localhost:3306/", strict, ErrSSRFBlocked},
		{"file:///etc/passwd", strict, ErrSSRFBlocked},
		{"https://example.com/", OutboundPolicy{}, ErrHostNotAllowed},
	}

	for _, tc := range cases {
		_, err := ValidateOutboundURL(tc.url, tc.policy)
		if tc.wantErr != nil {
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("url %q: want %v, got %v", tc.url, tc.wantErr, err)
			}
		} else if err != nil {
			t.Errorf("url %q: unexpected error %v", tc.url, err)
		}
	}
}

func TestRedactSecrets(t *testing.T) {
	out := RedactSecrets("DB pass=super_secret_123 key=short", []string{"super_secret_123", "short"})
	if out != "DB pass=[REDACTED] key=short" {
		t.Fatalf("unexpected redaction result: %q", out)
	}
}
