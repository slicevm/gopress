package content

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// EscHTML mimics WordPress's esc_html().
func EscHTML(s string) string {
	return html.EscapeString(s)
}

// EscAttr mimics WordPress's esc_attr().
func EscAttr(s string) string {
	return html.EscapeString(s)
}

// EscURL mimics WordPress's esc_url() — blocks javascript:/data:/vbscript: schemes.
func EscURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// Allow relative paths and fragment links
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "?") {
		return html.EscapeString(raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto", "tel", "ftp":
		return html.EscapeString(raw)
	default:
		return ""
	}
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9\-]+`)
var multiDashRe = regexp.MustCompile(`-+`)
var stripTagsRe = regexp.MustCompile(`<[^>]*>`)

// SanitizeTitle mimics WordPress's sanitize_title().
func SanitizeTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	s = strings.ReplaceAll(s, "_", "-")
	s = nonSlugRe.ReplaceAllString(s, "")
	s = multiDashRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// StripTags strips HTML tags (similar to wp_strip_all_tags).
func StripTags(s string) string {
	return strings.TrimSpace(stripTagsRe.ReplaceAllString(s, ""))
}

// SanitizeTextField mimics sanitize_text_field().
func SanitizeTextField(s string) string {
	s = StripTags(s)
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

var (
	wpAutopDoubleNLRe    = regexp.MustCompile(`\n\s*\n`)
	wpAutopBlockEdgeRe   = regexp.MustCompile(`(?i)^\s*</?(?:p|div|h[1-6]|ul|ol|li|dl|dt|dd|blockquote|pre|table|thead|tbody|tfoot|tr|td|th|form|fieldset|legend|section|article|header|footer|nav|aside|main|figure|figcaption|hr|script|style|svg|noscript|template|iframe|details|summary|address|!--)[\s/>]`)
	wpAutopContainsBlkRe = regexp.MustCompile(`(?i)</?(?:div|section|article|header|footer|nav|aside|main|ul|ol|li|table|thead|tbody|tfoot|tr|td|th|form|fieldset|blockquote|pre|figure|figcaption|h[1-6]|p|hr|script|style|svg|noscript|template|iframe|details|summary)[\s/>]`)
)

// WPAutop mimics canonical WordPress wpautop(): converts double newlines in prose into <p> blocks
// and single newlines in prose into <br />, while preserving block-level HTML trees (Elementor,
// Gutenberg, WooCommerce, forms, tables) without injecting stray <p> or <br /> tags between block tags.
func WPAutop(pee string) string {
	pee = strings.TrimSpace(pee)
	if pee == "" {
		return ""
	}
	pee = strings.ReplaceAll(pee, "\r\n", "\n")
	pee = strings.ReplaceAll(pee, "\r", "\n")
	blocks := wpAutopDoubleNLRe.Split(pee, -1)
	var out strings.Builder
	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		if wpAutopBlockEdgeRe.MatchString(blk) || wpAutopContainsBlkRe.MatchString(blk) {
			out.WriteString(blk)
			out.WriteByte('\n')
		} else {
			out.WriteString("<p>")
			out.WriteString(strings.ReplaceAll(blk, "\n", "<br />\n"))
			out.WriteString("</p>\n")
		}
	}
	return out.String()
}

// WPTexturize applies lightweight smart typography matching wptexturize basics.
func WPTexturize(s string) string {
	s = strings.ReplaceAll(s, "---", "&#8212;")
	s = strings.ReplaceAll(s, "--", "&#8211;")
	s = strings.ReplaceAll(s, "...", "&#8230;")
	return s
}
