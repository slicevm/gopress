package template

import (
	"fmt"
	"html"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/security"
)

// PatternDef represents a discovered WordPress block pattern from <theme>/patterns/*.php.
type PatternDef struct {
	Slug       string
	Title      string
	Categories []string
	RawBody    string
}

var (
	phpBlockRe     = regexp.MustCompile(`(?s)<\?php(.*?)\?>`)
	phpSingleStrRe = regexp.MustCompile(`'((?:\\'|[^'])*)'`)
	phpDoubleStrRe = regexp.MustCompile(`"((?:\\"|[^"])*)"`)
)

// LoadThemePatterns scans <themeDir>/patterns/*.php (and parentDir fallback) and indexes patterns by Slug.
func LoadThemePatterns(themeDir, parentDir string) map[string]PatternDef {
	out := make(map[string]PatternDef)
	loadDir := func(dir string) {
		if dir == "" {
			return
		}
		pDir, err := security.SafeJoin(dir, "patterns")
		if err != nil {
			return
		}
		entries, err := os.ReadDir(pDir)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".php") {
				continue
			}
			full, err := security.SafeJoin(pDir, ent.Name())
			if err != nil {
				continue
			}
			rawBytes, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			def := parsePatternFile(string(rawBytes), strings.TrimSuffix(ent.Name(), ".php"))
			if def.Slug != "" {
				out[def.Slug] = def
			}
		}
	}
	// Parent first, child overrides
	if parentDir != "" && parentDir != themeDir {
		loadDir(parentDir)
	}
	loadDir(themeDir)
	return out
}

func parsePatternFile(src, fallbackSlug string) PatternDef {
	def := PatternDef{Slug: fallbackSlug}
	body := src
	// Strip leading <?php /** ... */ ?> header block and parse WordPress pattern headers
	if strings.HasPrefix(strings.TrimSpace(src), "<?php") {
		if closeIdx := strings.Index(src, "?>"); closeIdx >= 0 {
			header := src[:closeIdx]
			for _, line := range strings.Split(header, "\n") {
				l := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "*"))
				if strings.HasPrefix(l, "Slug:") {
					def.Slug = strings.TrimSpace(strings.TrimPrefix(l, "Slug:"))
				} else if strings.HasPrefix(l, "Title:") {
					def.Title = strings.TrimSpace(strings.TrimPrefix(l, "Title:"))
				} else if strings.HasPrefix(l, "Categories:") {
					rawCats := strings.Split(strings.TrimPrefix(l, "Categories:"), ",")
					for _, c := range rawCats {
						if tc := strings.TrimSpace(c); tc != "" {
							def.Categories = append(def.Categories, tc)
						}
					}
				}
			}
			body = strings.TrimSpace(src[closeIdx+2:])
		}
	}
	def.RawBody = body
	return def
}

// EvaluatePatternMarkup safely evaluates standard WordPress block pattern inline PHP snippets
// (translation helpers __/_e/_x/esc_html_*/esc_attr_*, theme asset URIs, home_url, date('Y'))
// natively in Go without spawning a PHP interpreter.
func EvaluatePatternMarkup(raw, themeURL, homeURL string) string {
	themeURL = strings.TrimRight(themeURL, "/")
	homeURL = strings.TrimRight(homeURL, "/")
	return phpBlockRe.ReplaceAllStringFunc(raw, func(block string) string {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(block, "<?php"), "?>"))
		if inner == "" {
			return ""
		}
		// Extract string literals in order
		strs := extractPHPStrings(inner)
		lower := strings.ToLower(inner)

		switch {
		case strings.Contains(lower, "get_theme_file_uri") || strings.Contains(lower, "get_template_directory_uri") || strings.Contains(lower, "get_stylesheet_directory_uri"):
			if len(strs) > 0 {
				rel := strings.TrimLeft(strs[0], "/")
				return html.EscapeString(themeURL + "/" + rel)
			}
			return html.EscapeString(themeURL)
		case strings.Contains(lower, "home_url") || strings.Contains(lower, "site_url"):
			rel := "/"
			if len(strs) > 0 {
				rel = "/" + strings.TrimLeft(strs[0], "/")
			}
			return html.EscapeString(homeURL + rel)
		case strings.Contains(lower, "date(") || strings.Contains(lower, "wp_date("):
			return time.Now().Format("2006")
		case strings.Contains(lower, "sprintf("):
			if len(strs) >= 2 {
				tpl := strs[0]
				// Replace %s / %1$s placeholders with remaining string args cleanly
				res := tpl
				for i := 1; i < len(strs); i++ {
					ph := fmt.Sprintf("%%%d$s", i)
					if strings.Contains(res, ph) {
						res = strings.ReplaceAll(res, ph, strs[i])
					} else if strings.Contains(res, "%s") {
						res = strings.Replace(res, "%s", strs[i], 1)
					}
				}
				return res
			}
		case strings.Contains(lower, "esc_html") || strings.Contains(lower, "esc_attr"):
			if len(strs) > 0 {
				return escHTMLNoDoubleEncode(strs[0])
			}
		case strings.Contains(lower, "__(") || strings.Contains(lower, "_e(") || strings.Contains(lower, "_x("):
			if len(strs) > 0 {
				return strs[0]
			}
		}
		return ""
	})
}

var htmlEntityRe = regexp.MustCompile(`&(?:[a-zA-Z][a-zA-Z0-9]+|#\d+|#x[0-9a-fA-F]+);`)

// escHTMLNoDoubleEncode mirrors PHP's htmlspecialchars(..., ENT_QUOTES, 'UTF-8', false) / WP esc_html(),
// preserving already-encoded HTML entities like &nbsp; or &#8211;.
func escHTMLNoDoubleEncode(s string) string {
	if !strings.Contains(s, "&") {
		return html.EscapeString(s)
	}
	var out strings.Builder
	last := 0
	for _, loc := range htmlEntityRe.FindAllStringIndex(s, -1) {
		out.WriteString(html.EscapeString(s[last:loc[0]]))
		out.WriteString(s[loc[0]:loc[1]])
		last = loc[1]
	}
	out.WriteString(html.EscapeString(s[last:]))
	return out.String()
}

func extractPHPStrings(code string) []string {
	var out []string
	i := 0
	for i < len(code) {
		ch := code[i]
		if ch == '\'' || ch == '"' {
			quote := ch
			i++
			var sb strings.Builder
			for i < len(code) {
				if code[i] == '\\' && i+1 < len(code) {
					sb.WriteByte(code[i+1])
					i += 2
					continue
				}
				if code[i] == quote {
					i++
					break
				}
				sb.WriteByte(code[i])
				i++
			}
			out = append(out, sb.String())
			continue
		}
		i++
	}
	return out
}
