package content

import (
	"context"
	"regexp"
	"strings"
	"sync"
)

// ShortcodeFunc handles a WordPress shortcode invocation: [tag attr="val"]content[/tag].
type ShortcodeFunc func(ctx context.Context, atts map[string]string, innerContent string, tag string) (string, error)

// ShortcodeRegistry stores registered WordPress shortcodes (both Go and SliceVM-backed).
type ShortcodeRegistry struct {
	mu       sync.RWMutex
	handlers map[string]ShortcodeFunc
}

// NewShortcodeRegistry creates an empty ShortcodeRegistry.
func NewShortcodeRegistry() *ShortcodeRegistry {
	return &ShortcodeRegistry{handlers: make(map[string]ShortcodeFunc)}
}

// Add registers a shortcode tag handler (mimics add_shortcode).
func (r *ShortcodeRegistry) Add(tag string, fn ShortcodeFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[tag] = fn
}

// Remove deletes a shortcode tag handler (mimics remove_shortcode).
func (r *ShortcodeRegistry) Remove(tag string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.handlers, tag)
}

// Exists reports whether tag is registered (mimics shortcode_exists).
func (r *ShortcodeRegistry) Exists(tag string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.handlers[tag]
	return ok
}

// Tags returns all registered shortcode names.
func (r *ShortcodeRegistry) Tags() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		out = append(out, k)
	}
	return out
}

// ShortcodeAtts mimics WordPress's shortcode_atts($pairs, $atts).
func ShortcodeAtts(defaults, provided map[string]string) map[string]string {
	out := make(map[string]string, len(defaults))
	for k, v := range defaults {
		if pv, ok := provided[k]; ok {
			out[k] = pv
		} else {
			out[k] = v
		}
	}
	return out
}

var attrRe = regexp.MustCompile(`([\w-]+)\s*=\s*"([^"]*)"|([\w-]+)\s*=\s*'([^']*)'|([\w-]+)\s*=\s*([^\s'"]+)|"([^"]*)"|'([^']*)'|(\S+)`)

// ParseShortcodeAtts mimics shortcode_parse_atts().
func ParseShortcodeAtts(text string) map[string]string {
	atts := make(map[string]string)
	text = strings.TrimSpace(text)
	if text == "" {
		return atts
	}
	matches := attrRe.FindAllStringSubmatch(text, -1)
	posIdx := 0
	for _, m := range matches {
		switch {
		case m[1] != "":
			atts[strings.ToLower(m[1])] = m[2]
		case m[3] != "":
			atts[strings.ToLower(m[3])] = m[4]
		case m[5] != "":
			atts[strings.ToLower(m[5])] = m[6]
		case m[7] != "":
			atts[string(rune('0'+posIdx))] = m[7]
			posIdx++
		case m[8] != "":
			atts[string(rune('0'+posIdx))] = m[8]
			posIdx++
		case m[9] != "":
			atts[string(rune('0'+posIdx))] = m[9]
			posIdx++
		}
	}
	return atts
}

// DoShortcode expands all registered shortcodes in input (supports escaped [[tag]], self-closing, and enclosing forms).
func (r *ShortcodeRegistry) DoShortcode(ctx context.Context, input string) (string, error) {
	if !strings.Contains(input, "[") {
		return input, nil
	}
	r.mu.RLock()
	if len(r.handlers) == 0 {
		r.mu.RUnlock()
		return input, nil
	}
	handlers := make(map[string]ShortcodeFunc, len(r.handlers))
	tags := make([]string, 0, len(r.handlers))
	for k, fn := range r.handlers {
		handlers[k] = fn
		tags = append(tags, regexp.QuoteMeta(k))
	}
	r.mu.RUnlock()

	// RE2-safe (ReDoS-proof) shortcode matcher: tag must be followed by whitespace, '/', or ']'.
	openRe := regexp.MustCompile(`(\[?)\[(` + strings.Join(tags, "|") + `)((?:\s[^\]]*?)?)(/?)\](\]?)`)

	var out strings.Builder
	pos := 0
	for pos < len(input) {
		loc := openRe.FindStringSubmatchIndex(input[pos:])
		if loc == nil {
			out.WriteString(input[pos:])
			break
		}
		start := pos + loc[0]
		end := pos + loc[1]
		out.WriteString(input[pos:start])

		preBracket := input[pos+loc[2] : pos+loc[3]]
		tag := input[pos+loc[4] : pos+loc[5]]
		rawAtts := input[pos+loc[6] : pos+loc[7]]
		selfClose := input[pos+loc[8] : pos+loc[9]]
		postBracket := input[pos+loc[10] : pos+loc[11]]

		// Escaped [[shortcode]] -> [shortcode]
		if preBracket == "[" && postBracket == "]" {
			out.WriteString(input[start+1 : end-1])
			pos = end
			continue
		}

		innerContent := ""
		nextPos := end
		if selfClose == "" {
			closeTag := "[/" + tag + "]"
			if closeIdx := strings.Index(input[end:], closeTag); closeIdx >= 0 {
				innerContent = input[end : end+closeIdx]
				nextPos = end + closeIdx + len(closeTag)
			}
		}

		atts := ParseShortcodeAtts(rawAtts)
		rendered, err := handlers[tag](ctx, atts, innerContent, tag)
		if err != nil {
			return "", err
		}
		if preBracket == "[" {
			out.WriteByte('[')
		}
		out.WriteString(rendered)
		if postBracket == "]" {
			out.WriteByte(']')
		}
		pos = nextPos
	}
	return out.String(), nil
}
