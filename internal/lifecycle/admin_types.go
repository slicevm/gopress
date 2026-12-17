package lifecycle

import (
	"context"

	"github.com/gopress/gopress/internal/auth"
)

// AdminMenuItem describes a WordPress admin menu or submenu item dynamically registered
// via add_menu_page(), add_submenu_page(), add_options_page(), or add_*_page() inside a plugin sandbox.
type AdminMenuItem struct {
	ModuleSlug  string  `json:"module_slug"`
	ModuleName  string  `json:"module_name"`
	ParentSlug  string  `json:"parent_slug"`
	Title       string  `json:"title"`
	MenuTitle   string  `json:"menu_title"`
	Capability  string  `json:"capability"`
	Slug        string  `json:"slug"`
	Icon        string  `json:"icon,omitempty"`
	Position    float64 `json:"position"`
	HookSuffix  string  `json:"hook_suffix,omitempty"`
	HasCallback bool    `json:"has_callback"`
}

// EnqueuedAsset describes a CSS stylesheet or JS script registered via wp_enqueue_style / wp_enqueue_script.
type EnqueuedAsset struct {
	Handle   string   `json:"handle"`
	Src      string   `json:"src"`
	Deps     []string `json:"deps,omitempty"`
	Ver      string   `json:"ver,omitempty"`
	Media    string   `json:"media,omitempty"`
	InFooter bool     `json:"inFooter,omitempty"`
}

// LocalizedScript describes a wp_localize_script() JS object binding.
type LocalizedScript struct {
	Handle     string `json:"handle"`
	ObjectName string `json:"objectName"`
	Data       any    `json:"data"`
}

// InlineScriptBlock describes before/after code added via wp_add_inline_script().
type InlineScriptBlock struct {
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

// AdminPageRequest carries the full authenticated HTTP request context into a plugin admin screen.
type AdminPageRequest struct {
	PageSlug   string            `json:"page_slug"`
	PageNow    string            `json:"pagenow"`
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	User       *auth.User        `json:"user,omitempty"`
	GetParams  map[string]string `json:"get,omitempty"`
	PostParams map[string]string `json:"post,omitempty"`
	Cookies    map[string]string `json:"cookies,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	RawBody    string            `json:"raw_body,omitempty"`
}

// AdminPageResult captures the complete rendered output, assets, notices, and HTTP metadata of a plugin admin page.
type AdminPageResult struct {
	Found           bool                         `json:"found"`
	ModuleSlug      string                       `json:"module_slug,omitempty"`
	Title           string                       `json:"title,omitempty"`
	MenuTitle       string                       `json:"menu_title,omitempty"`
	Capability      string                       `json:"capability,omitempty"`
	HookSuffix      string                       `json:"hook_suffix,omitempty"`
	HTML            string                       `json:"html"`
	NoticesHTML     string                       `json:"notices_html,omitempty"`
	HeadHTML        string                       `json:"head_html,omitempty"`
	FooterHTML      string                       `json:"footer_html,omitempty"`
	Styles          []EnqueuedAsset              `json:"styles,omitempty"`
	Scripts         []EnqueuedAsset              `json:"scripts,omitempty"`
	InlineStyles    map[string][]string          `json:"inline_styles,omitempty"`
	InlineScripts   map[string]InlineScriptBlock `json:"inline_scripts,omitempty"`
	Localized       []LocalizedScript            `json:"localized,omitempty"`
	Redirect        *RedirectInfo                `json:"redirect,omitempty"`
	Headers         map[string]string            `json:"headers,omitempty"`
	ResponseHeaders []ResponseHeader             `json:"response_headers,omitempty"`
	StatusCode      int                          `json:"status_code,omitempty"`
	Exited          bool                         `json:"exited,omitempty"`
	MemoStatus      string                       `json:"-"`
}

// AdminNavNode represents a unified, WordPress-canonical admin sidebar navigation item
// combining core WordPress screens, plugin add_menu_page/add_submenu_page entries, and CPTs
// in exact WordPress position and parent-attachment order.
type AdminNavNode struct {
	ID         string         `json:"id"`                    // SPA route target: "dashboard", "posts", "cpt:product", "plugin:wc-settings", etc.
	Slug       string         `json:"slug"`                  // WordPress menu slug: "index.php", "edit.php", "woocommerce", "options-general.php"
	Label      string         `json:"label"`                 // Sanitized display label (HTML & count spans stripped)
	Title      string         `json:"title,omitempty"`       // Full page title
	Kind       string         `json:"kind"`                  // "core", "cpt", "plugin"
	Section    string         `json:"section"`               // "core", "extensions", "system"
	Position   float64        `json:"position"`              // Canonical WP menu position
	Icon       string         `json:"icon,omitempty"`        // Dashicon slug, data:image/svg+xml, or core icon token
	ModuleSlug string         `json:"module_slug,omitempty"` // Owning plugin sandbox slug (when plugin-provided)
	ModuleName string         `json:"module_name,omitempty"`
	ParentFile string         `json:"parent_file,omitempty"`
	URL        string         `json:"url,omitempty"`
	BadgeCount int            `json:"badge_count,omitempty"`
	HasPage    bool           `json:"has_page"`
	Children   []AdminNavNode `json:"children,omitempty"`
}

// AdminRuntimeBridge is an optional extension of RuntimeBridge implemented by SandboxManager
// for full dynamic plugin admin menu discovery and full-lifecycle admin page hosting.
type AdminRuntimeBridge interface {
	DiscoverAdminMenus(ctx context.Context, user *auth.User) ([]AdminMenuItem, error)
	RenderAdminPage(ctx context.Context, req AdminPageRequest) (*AdminPageResult, error)
	ApplyAdminFilter(ctx context.Context, tag string, val any, args []any) (any, error)
}
