# Writing Native GoPress Themes

[← Migrating WordPress](migrating-wordpress.md) · [Docs Home](README.md) · [Next: Writing Native Plugins →](native-plugins.md)

The fastest way to build a theme for GoPress is a **Zero-PHP Full Site Editing (FSE) Block Theme**. Because GoPress renders `theme.json` v3 Global Styles, block style variations, HTML templates, template parts, and Gutenberg blocks **natively in Go**, a pure FSE theme requires **zero PHP execution and zero SliceVM hop** on every page view — delivering sub-millisecond TTFB while remaining **100% portable back to standard WordPress 6.6+**.

---

## 1. Directory Structure

Create a folder under `wp-content/themes/<your-theme>/`:

```text
wp-content/themes/my-native-theme/
├── style.css                      # Theme header metadata + optional custom CSS
├── theme.json                     # v3 design tokens, palette, fonts, layout & global styles
├── templates/
│   ├── index.html                 # Required fallback template (marks this as an FSE Block Theme)
│   ├── front-page.html            # Static or blog front page
│   ├── page.html                  # Standard pages
│   ├── single.html                # Single blog posts
│   ├── single-<cpt>.html          # Optional single template for any Custom Post Type
│   ├── archive.html               # Category / tag / date archives
│   ├── search.html                # Search results
│   └── 404.html                   # Not Found page
├── parts/
│   ├── header.html                # Reusable header template part
│   └── footer.html                # Reusable footer template part
├── patterns/
│   └── hero.php                   # Reusable block patterns (evaluated natively in Go)
├── styles/
│   └── blocks/
│       └── button/
│           └── button-light.json  # WordPress 6.6+ block style variations
└── assets/
    ├── fonts/                     # Self-hosted .woff2 fonts referenced via file:./assets/fonts/...
    └── images/                    # Theme media
```

---

## 2. Minimal `style.css`

```css
/*
Theme Name: My Native GoPress Theme
Author: Your Team
Version: 1.0.0
Text Domain: my-native-theme
*/
```

GoPress automatically enqueues `style.css` for active FSE themes even when no `functions.php` exists.

---

## 3. Design System with `theme.json` (v3)

GoPress natively parses `theme.json` v2/v3, generates `--wp--preset--*` CSS custom properties, `@font-face` rules, root-padding-aware `.alignfull` rules, element styles, and block styles:

```json
{
  "$schema": "https://schemas.wp.org/trunk/theme.json",
  "version": 3,
  "settings": {
    "useRootPaddingAwareAlignments": true,
    "layout": {
      "contentSize": "760px",
      "wideSize": "1240px"
    },
    "color": {
      "palette": [
        { "slug": "base", "color": "#ffffff", "name": "Base" },
        { "slug": "main", "color": "#14111f", "name": "Main" },
        { "slug": "primary", "color": "#5b46f6", "name": "Primary" },
        { "slug": "surface", "color": "#f6f5ff", "name": "Surface" }
      ]
    },
    "spacing": {
      "spacingSizes": [
        { "slug": "small", "size": "1rem", "name": "Small" },
        { "slug": "medium", "size": "2rem", "name": "Medium" },
        { "slug": "large", "size": "4rem", "name": "Large" }
      ]
    },
    "typography": {
      "fontFamilies": [
        {
          "slug": "sans",
          "name": "Inter",
          "fontFamily": "'Inter', system-ui, sans-serif",
          "fontFace": [
            {
              "fontFamily": "Inter",
              "fontWeight": "400 700",
              "fontStyle": "normal",
              "src": ["file:./assets/fonts/inter-var.woff2"]
            }
          ]
        }
      ]
    }
  },
  "styles": {
    "color": {
      "background": "var:preset|color|base",
      "text": "var:preset|color|main"
    },
    "spacing": {
      "padding": {
        "left": "var:preset|spacing|medium",
        "right": "var:preset|spacing|medium"
      }
    },
    "typography": {
      "fontFamily": "var:preset|font-family|sans"
    },
    "elements": {
      "button": {
        "color": {
          "background": "var:preset|color|primary",
          "text": "var:preset|color|base"
        },
        "border": { "radius": "6px" }
      }
    }
  }
}
```

### Block Style Variations (`styles/blocks/**/*.json`)

GoPress automatically discovers WordPress 6.6+ block style variation JSON files under `styles/`:

```json
{
  "$schema": "https://schemas.wp.org/trunk/theme.json",
  "version": 3,
  "title": "Light Button",
  "slug": "button-light",
  "blockTypes": ["core/button"],
  "styles": {
    "color": {
      "background": "var:preset|color|base",
      "text": "var:preset|color|main"
    }
  }
}
```

Use it in any template or block with `"className": "is-style-button-light"`.

---

## 4. HTML Templates & Template Parts

**`parts/header.html`**
```html
<!-- wp:group {"align":"full","style":{"spacing":{"padding":{"top":"var:preset|spacing|small","bottom":"var:preset|spacing|small"}}},"layout":{"type":"constrained"}} -->
<div class="wp-block-group alignfull" style="padding-top:var(--wp--preset--spacing--small);padding-bottom:var(--wp--preset--spacing--small)">
  <!-- wp:group {"align":"wide","layout":{"type":"flex","justifyContent":"space-between"}} -->
  <div class="wp-block-group alignwide">
    <!-- wp:site-title {"level":0} /-->
    <!-- wp:navigation /-->
  </div>
  <!-- /wp:group -->
</div>
<!-- /wp:group -->
```

**`templates/page.html`**
```html
<!-- wp:template-part {"slug":"header","tagName":"header"} /-->
<!-- wp:group {"tagName":"main","layout":{"type":"constrained"}} -->
<main class="wp-block-group">
  <!-- wp:post-title {"level":1} /-->
  <!-- wp:post-content {"layout":{"type":"constrained"}} /-->
</main>
<!-- /wp:group -->
<!-- wp:template-part {"slug":"footer","tagName":"footer"} /-->
```

---

## 5. Dynamic Data Without PHP (Block Bindings & Query Loops)

GoPress natively supports:
- **`core/query` + `core/post-template`:** Query any post type (`post`, `page`, or custom CPTs) with pagination and taxonomy filtering.
- **WordPress 6.5+ Block Bindings (`metadata.bindings.content`):** Bind `core/paragraph` or `core/heading` directly to `core/post-meta` or custom entity meta/taxonomies without writing PHP templates.
- **Native Pattern Evaluation (`patterns/*.php`):** Standard `esc_html_e()`, `get_theme_file_uri()`, `home_url()`, and `date('Y')` calls inside `patterns/*.php` are evaluated natively in Go without booting a sandbox.

---

## 6. Adding Optional Dynamic Logic

If your theme also needs custom hooks, extra block stylesheets (`wp_enqueue_block_style`), or shortcodes, add a `functions.php` (or a GoPress-native TypeScript module — see [Writing Native Plugins](native-plugins.md)), run `gopress-transpile`, and activate the theme in `/wp-admin/` → **Appearance → Themes**. Users can further customize templates and Global Styles live in **Appearance → Site Editor** (`wp_template` & `wp_global_styles` DB overrides).

---

[← Migrating WordPress](migrating-wordpress.md) · [Docs Home](README.md) · [Next: Writing Native Plugins →](native-plugins.md)
