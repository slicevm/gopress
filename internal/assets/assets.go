package assets

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/gopress/gopress/internal/content"
)

// Asset represents an enqueued WordPress script or stylesheet (WP_Scripts / WP_Styles).
type Asset struct {
	Handle       string
	Src          string
	Deps         []string
	Version      string
	Media        string // styles only
	InFooter     bool   // scripts only
	Inline       []string
	InlineBefore []string
	InlineAfter  []string
	Localized    map[string]any
}

// Queue manages registered and enqueued styles and scripts with topological dependency sorting.
type Queue struct {
	mu             sync.RWMutex
	styles         map[string]*Asset
	scripts        map[string]*Asset
	enqueuedStyles []string
	enqueuedScript []string
}

// NewQueue creates an empty asset queue.
func NewQueue() *Queue {
	return &Queue{
		styles:  make(map[string]*Asset),
		scripts: make(map[string]*Asset),
	}
}

// RegisterStyle mimics wp_register_style().
func (q *Queue) RegisterStyle(handle, src string, deps []string, ver, media string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if media == "" {
		media = "all"
	}
	q.styles[handle] = &Asset{Handle: handle, Src: src, Deps: deps, Version: ver, Media: media}
}

// EnqueueStyle mimics wp_enqueue_style().
func (q *Queue) EnqueueStyle(handle, src string, deps []string, ver, media string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if src != "" || q.styles[handle] == nil {
		if media == "" {
			media = "all"
		}
		var prevInline []string
		if existing := q.styles[handle]; existing != nil {
			prevInline = existing.Inline
		}
		q.styles[handle] = &Asset{Handle: handle, Src: src, Deps: deps, Version: ver, Media: media, Inline: prevInline}
	}
	for _, h := range q.enqueuedStyles {
		if h == handle {
			return
		}
	}
	q.enqueuedStyles = append(q.enqueuedStyles, handle)
}

// RegisterScript mimics wp_register_script().
func (q *Queue) RegisterScript(handle, src string, deps []string, ver string, inFooter bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	prev := q.scripts[handle]
	a := &Asset{
		Handle: handle, Src: src, Deps: deps, Version: ver, InFooter: inFooter,
		Localized: make(map[string]any),
	}
	if prev != nil {
		a.InlineBefore = prev.InlineBefore
		a.InlineAfter = prev.InlineAfter
		for k, v := range prev.Localized {
			a.Localized[k] = v
		}
	}
	q.scripts[handle] = a
}

// EnqueueScript mimics wp_enqueue_script().
func (q *Queue) EnqueueScript(handle, src string, deps []string, ver string, inFooter bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if src != "" || q.scripts[handle] == nil {
		prev := q.scripts[handle]
		a := &Asset{
			Handle: handle, Src: src, Deps: deps, Version: ver, InFooter: inFooter,
			Localized: make(map[string]any),
		}
		if prev != nil {
			a.InlineBefore = prev.InlineBefore
			a.InlineAfter = prev.InlineAfter
			for k, v := range prev.Localized {
				a.Localized[k] = v
			}
		}
		q.scripts[handle] = a
	}
	for _, h := range q.enqueuedScript {
		if h == handle {
			return
		}
	}
	q.enqueuedScript = append(q.enqueuedScript, handle)
}

// AddInlineStyle mimics wp_add_inline_style($handle, $css).
func (q *Queue) AddInlineStyle(handle, css string) {
	if handle == "" || strings.TrimSpace(css) == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	st, ok := q.styles[handle]
	if !ok {
		st = &Asset{Handle: handle, Media: "all"}
		q.styles[handle] = st
	}
	st.Inline = append(st.Inline, css)
}

// AddInlineScript mimics wp_add_inline_script($handle, $code, $position).
// Matches WordPress core: attaches inline code to the handle without auto-enqueueing it.
func (q *Queue) AddInlineScript(handle, code, position string) {
	if handle == "" || strings.TrimSpace(code) == "" {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	sc, ok := q.scripts[handle]
	if !ok {
		sc = &Asset{Handle: handle, Localized: make(map[string]any)}
		q.scripts[handle] = sc
	}
	if strings.EqualFold(position, "before") {
		sc.InlineBefore = append(sc.InlineBefore, code)
	} else {
		sc.InlineAfter = append(sc.InlineAfter, code)
	}
}

// HasStyleContaining reports whether any enqueued stylesheet URL contains substr.
func (q *Queue) HasStyleContaining(substr string) bool {
	q.mu.RLock()
	defer q.mu.RUnlock()
	for _, h := range q.enqueuedStyles {
		if a, ok := q.styles[h]; ok && strings.Contains(a.Src, substr) {
			return true
		}
	}
	return false
}

// LocalizeScript mimics wp_localize_script($handle, $object_name, $l10n).
func (q *Queue) LocalizeScript(handle, objectName string, data any) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	sc, ok := q.scripts[handle]
	if !ok {
		sc = &Asset{Handle: handle, Localized: make(map[string]any)}
		q.scripts[handle] = sc
	}
	if sc.Localized == nil {
		sc.Localized = make(map[string]any)
	}
	sc.Localized[objectName] = data
	return true
}

// RenderStyles returns HTML <link> tags in dependency order for wp_head.
func (q *Queue) RenderStyles() string {
	return q.RenderStylesExcluding(nil)
}

// RenderStylesExcluding returns HTML <link> tags skipping any handles already rendered locally.
func (q *Queue) RenderStylesExcluding(skip map[string]bool) string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	ordered := resolveOrder(q.enqueuedStyles, q.styles)
	var b strings.Builder
	for _, a := range ordered {
		if skip[a.Handle] {
			continue
		}
		if a.Src != "" {
			href := withVersion(a.Src, a.Version)
			fmt.Fprintf(&b, "<link rel='stylesheet' id='%s-css' href='%s' media='%s' />\n",
				content.EscAttr(a.Handle), content.EscURL(href), content.EscAttr(a.Media))
		}
		if len(a.Inline) > 0 {
			fmt.Fprintf(&b, "<style id='%s-inline-css'>\n%s\n</style>\n",
				content.EscAttr(a.Handle), strings.Join(a.Inline, "\n"))
		}
	}
	return b.String()
}

// RenderScripts returns HTML <script> tags for header (inFooter=false) or footer (inFooter=true).
func (q *Queue) RenderScripts(inFooter bool) string {
	return q.RenderScriptsExcluding(inFooter, nil)
}

// RenderScriptsExcluding returns HTML <script> tags skipping handles already rendered locally.
func (q *Queue) RenderScriptsExcluding(inFooter bool, skip map[string]bool) string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	ordered := resolveOrder(q.enqueuedScript, q.scripts)
	var b strings.Builder
	for _, a := range ordered {
		if a.InFooter != inFooter || skip[a.Handle] {
			continue
		}
		for objName, data := range a.Localized {
			encoded, err := json.Marshal(data)
			if err == nil {
				fmt.Fprintf(&b, "<script id='%s-js-extra'>var %s = %s;</script>\n",
					content.EscAttr(a.Handle), objName, string(encoded))
			}
		}
		if len(a.InlineBefore) > 0 {
			fmt.Fprintf(&b, "<script id='%s-js-before'>\n%s\n</script>\n",
				content.EscAttr(a.Handle), strings.Join(a.InlineBefore, "\n"))
		}
		if a.Src != "" {
			src := withVersion(a.Src, a.Version)
			fmt.Fprintf(&b, "<script src='%s' id='%s-js'></script>\n",
				content.EscURL(src), content.EscAttr(a.Handle))
		}
		if len(a.InlineAfter) > 0 {
			fmt.Fprintf(&b, "<script id='%s-js-after'>\n%s\n</script>\n",
				content.EscAttr(a.Handle), strings.Join(a.InlineAfter, "\n"))
		}
	}
	return b.String()
}

func resolveOrder(enqueued []string, reg map[string]*Asset) []*Asset {
	visited := make(map[string]bool)
	var out []*Asset
	var visit func(string)
	visit = func(h string) {
		if visited[h] {
			return
		}
		visited[h] = true
		a, ok := reg[h]
		if !ok {
			return
		}
		for _, dep := range a.Deps {
			visit(dep)
		}
		out = append(out, a)
	}
	for _, h := range enqueued {
		visit(h)
	}
	return out
}

func withVersion(raw, ver string) string {
	if ver == "" {
		return raw
	}
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + "ver=" + ver
}
