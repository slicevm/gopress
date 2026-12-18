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

// QueueOp records a single replayable asset mutation so purity-memoized fragments can
// losslessly replay every style/script registration, enqueue, inline snippet, and localization.
type QueueOp struct {
	Kind       string   `json:"k"` // reg_style, enq_style, reg_script, enq_script, inline_style, inline_script, localize
	Handle     string   `json:"h"`
	Src        string   `json:"s,omitempty"`
	Deps       []string `json:"d,omitempty"`
	Version    string   `json:"v,omitempty"`
	Media      string   `json:"m,omitempty"`
	InFooter   bool     `json:"f,omitempty"`
	Code       string   `json:"c,omitempty"`
	Position   string   `json:"p,omitempty"`
	ObjectName string   `json:"o,omitempty"`
	Data       any      `json:"data,omitempty"`
}

// Queue manages registered and enqueued styles and scripts with topological dependency sorting.
type Queue struct {
	mu             sync.RWMutex
	styles         map[string]*Asset
	scripts        map[string]*Asset
	enqueuedStyles []string
	enqueuedScript []string
	printedStyles  map[string]bool
	printedScripts map[string]bool
	ops            []QueueOp
}

// Mark returns the current operation log cursor for capturing an asset delta across a hook/fragment.
func (q *Queue) Mark() int {
	if q == nil {
		return 0
	}
	q.mu.RLock()
	n := len(q.ops)
	q.mu.RUnlock()
	return n
}

// OpsSince returns a copy of all asset operations recorded since mark.
func (q *Queue) OpsSince(mark int) []QueueOp {
	if q == nil {
		return nil
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	if mark < 0 {
		mark = 0
	}
	if mark >= len(q.ops) {
		return nil
	}
	out := make([]QueueOp, len(q.ops)-mark)
	copy(out, q.ops[mark:])
	return out
}

// ReplayOps replays previously captured asset operations into this Queue in exact original order.
func (q *Queue) ReplayOps(ops []QueueOp) {
	if q == nil || len(ops) == 0 {
		return
	}
	for _, op := range ops {
		switch op.Kind {
		case "reg_style":
			q.RegisterStyle(op.Handle, op.Src, op.Deps, op.Version, op.Media)
		case "enq_style":
			q.EnqueueStyle(op.Handle, op.Src, op.Deps, op.Version, op.Media)
		case "reg_script":
			q.RegisterScript(op.Handle, op.Src, op.Deps, op.Version, op.InFooter)
		case "enq_script":
			q.EnqueueScript(op.Handle, op.Src, op.Deps, op.Version, op.InFooter)
		case "inline_style":
			q.AddInlineStyle(op.Handle, op.Code)
		case "inline_script":
			q.AddInlineScript(op.Handle, op.Code, op.Position)
		case "localize":
			q.LocalizeScript(op.Handle, op.ObjectName, op.Data)
		}
	}
}

// NewQueue creates an empty asset queue.
func NewQueue() *Queue {
	return &Queue{
		styles:         make(map[string]*Asset),
		scripts:        make(map[string]*Asset),
		printedStyles:  make(map[string]bool),
		printedScripts: make(map[string]bool),
	}
}

// RegisterDefaultWordPressAssets pre-registers WordPress Core's canonical default scripts and styles
// (mirroring wp_default_scripts / wp_default_styles) so plugins enqueueing dependencies like
// jquery, wp-hooks, wp-i18n, wp-api-fetch, react, underscore, or backbone resolve topologically.
func (q *Queue) RegisterDefaultWordPressAssets(siteBase string) {
	base := strings.TrimRight(siteBase, "/")
	regStyle := func(h, rel string, deps ...string) {
		src := ""
		if rel != "" {
			src = base + rel
		}
		q.RegisterStyle(h, src, deps, "", "all")
	}
	regStyle("dashicons", "/wp-includes/css/dashicons.min.css")
	regStyle("buttons", "/wp-includes/css/buttons.min.css")
	regStyle("common", "/wp-admin/css/common.min.css")
	regStyle("forms", "/wp-admin/css/forms.min.css")
	regStyle("wp-color-picker", "/wp-admin/css/color-picker.min.css")
	regStyle("wp-components", "/wp-includes/css/dist/components/style.min.css", "dashicons")
	regStyle("wp-auth-check", "/wp-includes/css/wp-auth-check.min.css", "dashicons")
	regStyle("media-views", "/wp-includes/css/media-views.min.css", "buttons", "dashicons")
	regStyle("imgareaselect", "/wp-includes/js/imgareaselect/imgareaselect.css")
	regStyle("editor-buttons", "/wp-includes/css/editor.min.css", "dashicons")

	reg := func(h, rel string, deps ...string) {
		src := ""
		if rel != "" {
			src = base + rel
		}
		q.RegisterScript(h, src, deps, "", false)
	}
	// Vendor / jQuery / Backbone / React
	reg("jquery-core", "/wp-includes/js/jquery/jquery.min.js")
	reg("jquery-migrate", "/wp-includes/js/jquery/jquery-migrate.min.js", "jquery-core")
	reg("jquery", "", "jquery-core", "jquery-migrate")
	reg("underscore", "/wp-includes/js/underscore.min.js")
	reg("backbone", "/wp-includes/js/backbone.min.js", "underscore", "jquery")
	reg("wp-util", "/wp-includes/js/wp-util.min.js", "underscore", "jquery")
	reg("wp-backbone", "/wp-includes/js/wp-backbone.min.js", "backbone", "wp-util")
	reg("lodash", "/wp-includes/js/dist/vendor/lodash.min.js")
	q.AddInlineScript("lodash", "window.lodash = _.noConflict();", "after")
	reg("moment", "/wp-includes/js/dist/vendor/moment.min.js")
	reg("regenerator-runtime", "/wp-includes/js/dist/vendor/regenerator-runtime.min.js")
	reg("wp-polyfill", "/wp-includes/js/dist/vendor/wp-polyfill.min.js", "regenerator-runtime")
	reg("react", "/wp-includes/js/dist/vendor/react.min.js")
	reg("react-dom", "/wp-includes/js/dist/vendor/react-dom.min.js", "react")
	reg("react-jsx-runtime", "/wp-includes/js/dist/vendor/react-jsx-runtime.min.js", "react")
	reg("imagesloaded", "/wp-includes/js/imagesloaded.min.js")
	reg("masonry", "/wp-includes/js/masonry.min.js", "imagesloaded")
	reg("hoverIntent", "/wp-includes/js/hoverIntent.min.js", "jquery")
	reg("heartbeat", "/wp-includes/js/heartbeat.min.js", "jquery", "wp-hooks")
	reg("utils", "/wp-includes/js/utils.min.js")
	reg("common", "/wp-admin/js/common.min.js", "jquery", "hoverIntent", "utils", "wp-a11y")
	reg("quicktags", "/wp-includes/js/quicktags.min.js", "jquery")
	reg("wplink", "/wp-includes/js/wplink.min.js", "jquery", "wp-a11y", "wp-i18n")
	// jQuery UI
	reg("jquery-ui-core", "/wp-includes/js/jquery/ui/core.min.js", "jquery")
	reg("jquery-ui-mouse", "/wp-includes/js/jquery/ui/mouse.min.js", "jquery-ui-core")
	reg("jquery-ui-draggable", "/wp-includes/js/jquery/ui/draggable.min.js", "jquery-ui-core", "jquery-ui-mouse")
	reg("jquery-ui-droppable", "/wp-includes/js/jquery/ui/droppable.min.js", "jquery-ui-draggable")
	reg("jquery-ui-resizable", "/wp-includes/js/jquery/ui/resizable.min.js", "jquery-ui-core", "jquery-ui-mouse")
	reg("jquery-ui-selectable", "/wp-includes/js/jquery/ui/selectable.min.js", "jquery-ui-core", "jquery-ui-mouse")
	reg("jquery-ui-sortable", "/wp-includes/js/jquery/ui/sortable.min.js", "jquery-ui-core", "jquery-ui-mouse")
	reg("jquery-ui-slider", "/wp-includes/js/jquery/ui/slider.min.js", "jquery-ui-core", "jquery-ui-mouse")
	reg("jquery-ui-datepicker", "/wp-includes/js/jquery/ui/datepicker.min.js", "jquery-ui-core")
	reg("jquery-ui-dialog", "/wp-includes/js/jquery/ui/dialog.min.js", "jquery-ui-core", "jquery-ui-draggable", "jquery-ui-resizable")
	reg("jquery-ui-tabs", "/wp-includes/js/jquery/ui/tabs.min.js", "jquery-ui-core")
	reg("jquery-ui-tooltip", "/wp-includes/js/jquery/ui/tooltip.min.js", "jquery-ui-core")
	reg("jquery-ui-menu", "/wp-includes/js/jquery/ui/menu.min.js", "jquery-ui-core")
	reg("jquery-ui-autocomplete", "/wp-includes/js/jquery/ui/autocomplete.min.js", "jquery-ui-core", "jquery-ui-menu")
	reg("jquery-ui-accordion", "/wp-includes/js/jquery/ui/accordion.min.js", "jquery-ui-core")
	reg("jquery-ui-button", "/wp-includes/js/jquery/ui/button.min.js", "jquery-ui-core")
	reg("jquery-ui-progressbar", "/wp-includes/js/jquery/ui/progressbar.min.js", "jquery-ui-core")
	reg("jquery-ui-spinner", "/wp-includes/js/jquery/ui/spinner.min.js", "jquery-ui-core", "jquery-ui-button")
	reg("jquery-ui-widget", "", "jquery-ui-core")
	reg("jquery-ui-position", "", "jquery-ui-core")
	reg("iris", "/wp-admin/js/iris.min.js", "jquery-ui-draggable", "jquery-ui-slider")
	reg("wp-color-picker", "/wp-admin/js/color-picker.min.js", "iris", "wp-i18n")
	// WordPress @wordpress/* packages
	reg("wp-hooks", "/wp-includes/js/dist/hooks.min.js")
	reg("wp-i18n", "/wp-includes/js/dist/i18n.min.js", "wp-hooks")
	reg("wp-dom-ready", "/wp-includes/js/dist/dom-ready.min.js")
	reg("wp-url", "/wp-includes/js/dist/url.min.js")
	reg("wp-escape-html", "/wp-includes/js/dist/escape-html.min.js")
	reg("wp-html-entities", "/wp-includes/js/dist/html-entities.min.js")
	reg("wp-is-shallow-equal", "/wp-includes/js/dist/is-shallow-equal.min.js")
	reg("wp-deprecated", "/wp-includes/js/dist/deprecated.min.js", "wp-hooks")
	reg("wp-warning", "/wp-includes/js/dist/warning.min.js")
	reg("wp-priority-queue", "/wp-includes/js/dist/priority-queue.min.js")
	reg("wp-private-apis", "/wp-includes/js/dist/private-apis.min.js")
	reg("wp-a11y", "/wp-includes/js/dist/a11y.min.js", "wp-dom-ready", "wp-i18n")
	reg("wp-dom", "/wp-includes/js/dist/dom.min.js", "wp-deprecated")
	reg("wp-keycodes", "/wp-includes/js/dist/keycodes.min.js", "wp-i18n")
	reg("wp-blob", "/wp-includes/js/dist/blob.min.js")
	reg("wp-undo-manager", "/wp-includes/js/dist/undo-manager.min.js", "wp-is-shallow-equal")
	reg("wp-element", "/wp-includes/js/dist/element.min.js", "react", "react-dom", "react-jsx-runtime", "wp-escape-html")
	reg("wp-theme", "/wp-includes/js/dist/theme.min.js", "wp-element", "wp-private-apis")
	reg("wp-primitives", "/wp-includes/js/dist/primitives.min.js", "wp-element")
	reg("wp-compose", "/wp-includes/js/dist/compose.min.js", "react", "react-jsx-runtime", "wp-deprecated", "wp-dom", "wp-element", "wp-is-shallow-equal", "wp-keycodes", "wp-priority-queue", "wp-private-apis", "wp-undo-manager")
	reg("wp-redux-routine", "/wp-includes/js/dist/redux-routine.min.js")
	reg("wp-data", "/wp-includes/js/dist/data.min.js", "wp-compose", "wp-deprecated", "wp-element", "wp-is-shallow-equal", "wp-priority-queue", "wp-private-apis", "wp-redux-routine")
	reg("wp-api-fetch", "/wp-includes/js/dist/api-fetch.min.js", "wp-hooks", "wp-i18n", "wp-private-apis", "wp-url")
	reg("wp-date", "/wp-includes/js/dist/date.min.js", "moment", "wp-deprecated")
	reg("wp-rich-text", "/wp-includes/js/dist/rich-text.min.js", "wp-a11y", "wp-deprecated", "wp-element", "wp-escape-html", "wp-i18n", "wp-keycodes", "wp-private-apis")
	reg("wp-notices", "/wp-includes/js/dist/notices.min.js", "wp-a11y", "wp-data")
	reg("wp-components", "/wp-includes/js/dist/components.min.js", "react", "react-dom", "react-jsx-runtime", "wp-a11y", "wp-compose", "wp-date", "wp-deprecated", "wp-dom", "wp-element", "wp-escape-html", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-keycodes", "wp-primitives", "wp-private-apis", "wp-rich-text", "wp-theme", "wp-warning")
	reg("wp-core-data", "/wp-includes/js/dist/core-data.min.js", "wp-api-fetch", "wp-data", "wp-deprecated", "wp-html-entities", "wp-private-apis", "wp-url")
	reg("wp-blocks", "/wp-includes/js/dist/blocks.min.js", "wp-blob", "wp-data", "wp-deprecated", "wp-dom", "wp-element", "wp-hooks", "wp-html-entities", "wp-i18n", "wp-is-shallow-equal", "wp-private-apis", "wp-rich-text", "wp-warning")
	reg("wp-plugins", "/wp-includes/js/dist/plugins.min.js", "wp-compose", "wp-deprecated", "wp-element", "wp-hooks", "wp-is-shallow-equal", "wp-primitives")
	reg("wp-preferences", "/wp-includes/js/dist/preferences.min.js", "wp-data", "wp-deprecated", "wp-private-apis")
	reg("wp-viewport", "/wp-includes/js/dist/viewport.min.js", "wp-compose", "wp-data", "wp-element")
	reg("wp-wordcount", "/wp-includes/js/dist/wordcount.min.js")
	reg("wp-shortcode", "/wp-includes/js/dist/shortcode.min.js")
	reg("wp-autop", "/wp-includes/js/dist/autop.min.js")
	reg("wp-token-list", "/wp-includes/js/dist/token-list.min.js")
	reg("wp-keyboard-shortcuts", "/wp-includes/js/dist/keyboard-shortcuts.min.js", "wp-data", "wp-element", "wp-keycodes")
	reg("wp-commands", "/wp-includes/js/dist/commands.min.js", "react-jsx-runtime", "wp-components", "wp-data", "wp-element", "wp-i18n", "wp-keyboard-shortcuts", "wp-keycodes", "wp-primitives", "wp-private-apis")
	reg("wp-router", "/wp-includes/js/dist/router.min.js", "react-jsx-runtime", "wp-element", "wp-private-apis", "wp-url")
	reg("wp-auth-check", "/wp-includes/js/wp-auth-check.min.js", "heartbeat")
	reg("media-models", "/wp-includes/js/media-models.min.js", "wp-backbone")
	reg("media-views", "/wp-includes/js/media-views.min.js", "utils", "media-models", "wp-plupload", "jquery-ui-sortable", "wp-mediaelement", "wp-api-request", "wp-a11y", "clipboard")
	reg("media-editor", "/wp-includes/js/media-editor.min.js", "shortcode", "media-views")
	reg("shortcode", "/wp-includes/js/shortcode.min.js", "underscore")
	reg("wp-api-request", "/wp-includes/js/api-request.min.js", "jquery")
	reg("clipboard", "/wp-includes/js/clipboard.min.js")
}

// RegisterStyle mimics wp_register_style().
func (q *Queue) RegisterStyle(handle, src string, deps []string, ver, media string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if media == "" {
		media = "all"
	}
	q.styles[handle] = &Asset{Handle: handle, Src: src, Deps: deps, Version: ver, Media: media}
	q.ops = append(q.ops, QueueOp{Kind: "reg_style", Handle: handle, Src: src, Deps: append([]string(nil), deps...), Version: ver, Media: media})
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
	q.ops = append(q.ops, QueueOp{Kind: "enq_style", Handle: handle, Src: src, Deps: append([]string(nil), deps...), Version: ver, Media: media})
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
	q.ops = append(q.ops, QueueOp{Kind: "reg_script", Handle: handle, Src: src, Deps: append([]string(nil), deps...), Version: ver, InFooter: inFooter})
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
	q.ops = append(q.ops, QueueOp{Kind: "enq_script", Handle: handle, Src: src, Deps: append([]string(nil), deps...), Version: ver, InFooter: inFooter})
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
	q.ops = append(q.ops, QueueOp{Kind: "inline_style", Handle: handle, Code: css})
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
	q.ops = append(q.ops, QueueOp{Kind: "inline_script", Handle: handle, Code: code, Position: position})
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
	q.ops = append(q.ops, QueueOp{Kind: "localize", Handle: handle, ObjectName: objectName, Data: data})
	return true
}

// RenderStyles returns HTML <link> tags in dependency order for wp_head.
func (q *Queue) RenderStyles() string {
	return q.RenderStylesExcluding(nil)
}

// RenderStylesExcluding returns HTML <link> tags skipping any handles already rendered locally.
func (q *Queue) RenderStylesExcluding(skip map[string]bool) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	ordered := resolveOrder(q.enqueuedStyles, q.styles)
	var b strings.Builder
	for _, a := range ordered {
		if skip[a.Handle] || q.printedStyles[a.Handle] {
			continue
		}
		q.printedStyles[a.Handle] = true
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
	q.mu.Lock()
	defer q.mu.Unlock()
	ordered := resolveOrder(q.enqueuedScript, q.scripts)
	var b strings.Builder
	for _, a := range ordered {
		if (!inFooter && a.InFooter) || skip[a.Handle] || q.printedScripts[a.Handle] {
			continue
		}
		q.printedScripts[a.Handle] = true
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
