package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/smtp"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/security"
)

// Response mirrors WordPress's wp_remote_request() return map.
type Response struct {
	StatusCode int               `json:"status_code"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

// Client executes SSRF- and capability-guarded outbound HTTP requests (wp_remote_get/post).
type Client struct {
	httpClient *http.Client
	policy     security.OutboundPolicy
}

// NewClient constructs a guarded outbound HTTP client.
func NewClient(policy security.OutboundPolicy) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("httpapi: too many redirects")
				}
				_, err := security.ValidateOutboundURL(req.URL.String(), policy)
				return err
			},
		},
		policy: policy,
	}
}

// Request performs an outbound HTTP request after enforcing SSRF + allowlist policy.
func (c *Client) Request(ctx context.Context, method, rawURL string, headers map[string]string, body string) (*Response, error) {
	if _, err := security.ValidateOutboundURL(rawURL, c.policy); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "GoPress/0.1 (WordPress-Compatible)")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	hdrs := make(map[string]string, len(resp.Header))
	for k, v := range resp.Header {
		hdrs[strings.ToLower(k)] = strings.Join(v, ", ")
	}
	return &Response{
		StatusCode: resp.StatusCode,
		Headers:    hdrs,
		Body:       string(data),
	}, nil
}

// MailMessage represents an email dispatched via wp_mail().
type MailMessage struct {
	To      []string          `json:"to"`
	Subject string            `json:"subject"`
	Message string            `json:"message"`
	Headers map[string]string `json:"headers"`
}

// Mailer sends wp_mail() emails via SMTP (e.g. Mailpit) or records them in memory during tests.
type Mailer struct {
	host     string
	port     int
	from     string
	record   bool
	mu       sync.Mutex
	recorded []MailMessage
}

// NewMailer creates an SMTP-backed Mailer. If host is empty, emails are recorded in memory.
func NewMailer(host string, port int, from string) *Mailer {
	return &Mailer{
		host:   host,
		port:   port,
		from:   from,
		record: host == "",
	}
}

// Recorded returns emails captured in memory (for unit tests).
func (m *Mailer) Recorded() []MailMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MailMessage, len(m.recorded))
	copy(out, m.recorded)
	return out
}

// Send dispatches a wp_mail() message.
func (m *Mailer) Send(msg MailMessage) error {
	m.mu.Lock()
	m.recorded = append(m.recorded, msg)
	m.mu.Unlock()

	if m.record || m.host == "" {
		return nil
	}
	from := m.from
	fromHeader := m.from
	if f, ok := msg.Headers["From"]; ok && f != "" {
		if addr := extractEmailAddr(f); strings.Contains(addr, "@") {
			from = addr
			fromHeader = sanitizeHeader(f)
		}
	}
	var rcpts []string
	for _, raw := range msg.To {
		for _, part := range strings.Split(raw, ",") {
			if addr := extractEmailAddr(part); addr != "" {
				rcpts = append(rcpts, addr)
			}
		}
	}
	if len(rcpts) == 0 {
		return nil
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", fromHeader)
	fmt.Fprintf(&buf, "To: %s\r\n", sanitizeHeader(strings.Join(msg.To, ", ")))
	fmt.Fprintf(&buf, "Subject: %s\r\n", sanitizeHeader(msg.Subject))
	for k, v := range msg.Headers {
		if strings.EqualFold(k, "From") || strings.EqualFold(k, "To") || strings.EqualFold(k, "Subject") {
			continue
		}
		fmt.Fprintf(&buf, "%s: %s\r\n", sanitizeHeader(k), sanitizeHeader(v))
	}
	buf.WriteString("\r\n")
	buf.WriteString(msg.Message)

	addr := fmt.Sprintf("%s:%d", m.host, m.port)
	return smtp.SendMail(addr, nil, from, rcpts, buf.Bytes())
}

func sanitizeHeader(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return v
}

func extractEmailAddr(raw string) string {
	if i := strings.IndexByte(raw, '<'); i >= 0 {
		if j := strings.IndexByte(raw[i:], '>'); j > 0 {
			return strings.TrimSpace(raw[i+1 : i+j])
		}
	}
	return strings.TrimSpace(raw)
}
