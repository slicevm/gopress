package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SkillDoc represents a progressive-disclosure skill playbook that the agent loads on demand
// via `site_read_skill` instead of bloating the base system prompt.
type SkillDoc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

var builtinSkills = map[string]SkillDoc{
	"gopress-plugin-authoring": {
		Name:        "gopress-plugin-authoring",
		Description: "Rules and templates for authoring OCap-safe WordPress plugins that transpile 100% cleanly into GoPress SliceVM .cas sandboxes.",
		Content: `# GoPress Plugin Authoring Skill

## Architecture & Constraints
- Plugins live in ` + "`wp-content/plugins/<slug>/<slug>.php`" + ` with standard WordPress header comments (` + "`Plugin Name:`" + `, ` + "`Version:`" + `, ` + "`Description:`" + `).
- GoPress transpiles PHP via nikic/PHP-Parser v5 into ES2022 JS and runs each plugin inside an isolated OCap SliceVM micro-VM (` + "`.cas`" + `).
- NEVER use ` + "`eval()`" + `, ` + "`shell_exec()`" + `, ` + "`system()`" + `, or raw filesystem traversal outside the plugin directory.

## Recommended Patterns
1. **Custom Post Types & Taxonomies:** Register inside ` + "`add_action('init', ...)`" + ` using ` + "`register_post_type()`" + ` with ` + "`labels => ['name' => ..., 'singular_name' => ...]`" + `, ` + "`public => true`" + `, ` + "`show_in_menu => true`" + `, ` + "`show_in_rest => true`" + `.
2. **Shortcodes:** Register via ` + "`add_shortcode('tag', 'callback')`" + `. Always return a string (or use ` + "`ob_start(); ... return ob_get_clean();`" + `) and escape output with ` + "`esc_html()`" + `, ` + "`esc_attr()`" + `, ` + "`esc_url()`" + `.
3. **Database Queries:** Always use ` + "`global $wpdb; $wpdb->prepare(...)`" + `. Never interpolate untrusted input into SQL.
4. **Admin Pages:** Use ` + "`add_menu_page()`" + ` / ` + "`add_submenu_page()`" + ` / ` + "`add_options_page()`" + ` inside ` + "`add_action('admin_menu', ...)`" + `. Protect forms with ` + "`wp_nonce_field()`" + ` + ` + "`check_admin_referer()`" + `.
5. **REST Endpoints:** Register via ` + "`register_rest_route('myplugin/v1', '/items', [...])`" + ` inside ` + "`rest_api_init`" + ` with explicit ` + "`permission_callback`" + `.

## Mandatory Verification Cycle
After creating or editing any PHP file:
1. Run ` + "`verify_transpile_and_pack(kind='plugin', slug='<slug>')`" + ` to confirm 0 parse errors and clean ES2022/.cas compilation.
2. Run ` + "`verify_http_route(path='/')`" + ` (or your new route) to confirm HTTP 200 and expected rendered output.`,
	},
	"gopress-fse-theming": {
		Name:        "gopress-fse-theming",
		Description: "Guide for modern WordPress Full Site Editing (FSE) themes: theme.json v3 tokens, block templates, template parts, and patterns in GoPress.",
		Content: `# GoPress FSE Block Theming Skill

## Native Go FSE Engine
GoPress renders modern WordPress Block Themes natively in Go with zero PHP overhead:
- ` + "`theme.json`" + ` (v2 & v3): Compiled directly into ` + "`--wp--preset--*`" + ` CSS custom properties and global styles.
- ` + "`templates/*.html`" + `: ` + "`index.html`" + `, ` + "`front-page.html`" + `, ` + "`single.html`" + `, ` + "`page.html`" + `, ` + "`archive.html`" + `, ` + "`404.html`" + `.
- ` + "`parts/*.html`" + `: ` + "`header.html`" + `, ` + "`footer.html`" + `, ` + "`sidebar.html`" + ` included via ` + "`<!-- wp:template-part {\"slug\":\"header\"} /-->`" + `.
- ` + "`patterns/*.php`" + `: Evaluated natively for reusable block layouts.

## Best Practices
- Prefer ` + "`var:preset|color|<slug>`" + ` and ` + "`var:preset|spacing|<slug>`" + ` tokens in ` + "`theme.json`" + `.
- Keep template HTML valid Gutenberg block comments (` + "`<!-- wp:group -->...<!-- /wp:group -->`" + `).
- Verify live rendering with ` + "`verify_http_route(path='/')`" + ` after any template or ` + "`theme.json`" + ` change.`,
	},
	"gopress-woocommerce-ext": {
		Name:        "gopress-woocommerce-ext",
		Description: "Patterns for extending WooCommerce cleanly in GoPress (HPOS orders, Store API, product hooks, checkout customization).",
		Content: `# GoPress WooCommerce Extension Skill

- Always check ` + "`if ( ! class_exists( 'WooCommerce' ) ) return;`" + ` inside ` + "`plugins_loaded`" + `.
- Use HPOS-safe CRUD (` + "`wc_get_order()`" + `, ` + "`wc_get_product()`" + `, ` + "`$order->update_meta_data()`" + `, ` + "`$order->save()`" + `) rather than direct ` + "`wp_posts`" + ` SQL on orders.
- Customize storefront display using standard hooks (` + "`woocommerce_before_shop_loop`" + `, ` + "`woocommerce_after_shop_loop_item_title`" + `, ` + "`woocommerce_cart_calculate_fees`" + `).
- Verify REST Store API endpoints via ` + "`verify_http_route(path='/wp-json/wc/store/v1/products')`" + `.`,
	},
	"gopress-debugging": {
		Name:        "gopress-debugging",
		Description: "Diagnostic workflow for troubleshooting transpiler issues, SliceVM OCap denials, fuel/memory limits, and HTTP traces.",
		Content: `# GoPress Debugging Skill

1. Call ` + "`site_inspect_architecture()`" + ` to inspect active theme, plugins, CPTs, shortcodes, REST namespaces, and recent HTTP traces.
2. Call ` + "`admin_transpiler_xray()`" + ` to inspect clean vs unsupported AST nodes in ` + "`bundles/report.json`" + `.
3. Use ` + "`fs_grep`" + ` + ` + "`fs_read_file`" + ` to pinpoint the exact PHP file and line before proposing edits.
4. Use ` + "`staged: true`" + ` with ` + "`fs_write_file`" + `/` + "`fs_edit_file`" + `, run ` + "`verify_transpile_and_pack`" + ` and ` + "`verify_run_plugin_test`" + `, then call ` + "`stage_promote`" + ` for atomic hot-deploy.`,
	},
	"gopress-native-ts-plugins": {
		Name:        "gopress-native-ts-plugins",
		Description: "Guide for authoring ultra-fast GoPress Native TypeScript plugins compiled directly to zero-trust SliceVM .cas bundles with sub-millisecond execution.",
		Content: `# GoPress Native TypeScript Plugin Skill

## Structure
- Place files in ` + "`plugins/<slug>/index.ts`" + ` and optional ` + "`plugins/<slug>/plugin.json`" + ` (` + "`{\"name\":\"...\",\"version\":\"1.0.0\",\"description\":\"...\"}`" + `).
- Add unit tests in ` + "`plugins/<slug>/<slug>.test.ts`" + ` using standard assertions or ` + "`test(...)`" + ` blocks executed by SliceVM Time-Travel Tests (` + "`verify_run_plugin_test`" + `).

## Workflow (Staging -> Test -> Atomic Hot-Deploy)
1. Call ` + "`fs_write_file`" + ` with ` + "`staged: true`" + ` to write ` + "`plugins/<slug>/index.ts`" + `, ` + "`plugin.json`" + `, and ` + "`<slug>.test.ts`" + `.
2. Call ` + "`workspace_checkpoint(name='v1')`" + ` before refactors.
3. Call ` + "`verify_pack_ts_plugin(slug='<slug>')`" + ` (` + "`slice check`" + ` + ` + "`slice pack`" + `) and ` + "`verify_run_plugin_test(slug='<slug>', language='ts')`" + ` (ephemeral zero-trust SliceVM execution).
4. Once green, call ` + "`stage_promote()`" + ` to present ONE atomic diff + verified test badge for Approve & Hot-Deploy.`,
	},
}

// ListSkills returns compact metadata (name + 1-line description) for progressive disclosure.
func ListSkills() []map[string]string {
	keys := make([]string, 0, len(builtinSkills))
	for k := range builtinSkills {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		s := builtinSkills[k]
		out = append(out, map[string]string{"name": s.Name, "description": s.Description})
	}
	return out
}

// ReadSkill retrieves the full playbook content for a skill by name.
func ReadSkill(name string) (SkillDoc, bool) {
	s, ok := builtinSkills[strings.TrimSpace(name)]
	return s, ok
}

// BuildWorkspaceRepoMap constructs a concise Aider-style structural map of site themes and plugins
// so the coding agent immediately understands where to read and extend files without context bloat.
func BuildWorkspaceRepoMap(contentDir string, maxEntries int) string {
	if maxEntries <= 0 {
		maxEntries = 80
	}
	var lines []string
	scanRoot := func(label, root string) {
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			if len(lines) >= maxEntries {
				return
			}
			name := ent.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(root, name)
			if ent.IsDir() {
				// Summarize directory with key files (theme.json, style.css, main php)
				var highlights []string
				sub, _ := os.ReadDir(full)
				for _, s := range sub {
					sn := s.Name()
					if sn == "theme.json" || sn == "style.css" || sn == "functions.php" || sn == name+".php" || sn == "templates" || sn == "parts" || sn == "patterns" {
						highlights = append(highlights, sn)
					}
				}
				if len(highlights) > 0 {
					lines = append(lines, fmt.Sprintf("- %s/%s/ (%s)", label, name, strings.Join(highlights, ", ")))
				} else {
					lines = append(lines, fmt.Sprintf("- %s/%s/", label, name))
				}
			} else if strings.HasSuffix(name, ".php") {
				lines = append(lines, fmt.Sprintf("- %s/%s", label, name))
			}
		}
	}

	scanRoot("themes", filepath.Join(".", "themes"))
	if contentDir != "" {
		scanRoot("themes", filepath.Join(contentDir, "themes"))
		scanRoot("plugins", filepath.Join(contentDir, "plugins"))
		scanRoot("wp-plugins", filepath.Join(contentDir, "wordpress", "wp-content", "plugins"))
	}
	if len(lines) == 0 {
		return "(no site themes or plugins found)"
	}
	// Deduplicate preserving order
	seen := make(map[string]bool)
	uniq := make([]string, 0, len(lines))
	for _, l := range lines {
		if !seen[l] {
			seen[l] = true
			uniq = append(uniq, l)
		}
	}
	return strings.Join(uniq, "\n")
}
