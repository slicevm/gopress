package httpapi

import (
	"context"
	"errors"
	"testing"

	"github.com/gopress/gopress/internal/security"
)

func TestClientBlocksSSRFAndUnallowedHosts(t *testing.T) {
	c := NewClient(security.OutboundPolicy{
		AllowPrivateNetworks: false,
		AllowedHosts:         []string{"*.akismet.com"},
	})
	if _, err := c.Request(context.Background(), "GET", "http://127.0.0.1:8080/secret", nil, ""); !errors.Is(err, security.ErrSSRFBlocked) {
		t.Fatalf("expected SSRF block, got %v", err)
	}
	if _, err := c.Request(context.Background(), "GET", "https://evil.example.com/", nil, ""); !errors.Is(err, security.ErrHostNotAllowed) {
		t.Fatalf("expected allowlist block, got %v", err)
	}
}

func TestMailerInMemoryRecording(t *testing.T) {
	m := NewMailer("", 0, "wordpress@gopress.local")
	err := m.Send(MailMessage{
		To:      []string{"admin@gopress.local"},
		Subject: "Hello\r\nBcc: evil@attacker.com",
		Message: "Test body",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(m.Recorded()) != 1 {
		t.Fatalf("expected 1 recorded email")
	}
}

func TestExtractEmailAddrAndSanitizeHeader(t *testing.T) {
	cases := map[string]string{
		"Store Admin <admin@gopress.dev>": "admin@gopress.dev",
		"  grace@gopress.dev  ":           "grace@gopress.dev",
		"false":                           "false",
	}
	for in, want := range cases {
		if got := extractEmailAddr(in); got != want {
			t.Errorf("extractEmailAddr(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sanitizeHeader("Hi\r\nBcc: evil@x.test"); got != "HiBcc: evil@x.test" {
		t.Errorf("sanitizeHeader failed: %q", got)
	}
}
