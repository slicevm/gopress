package template

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/query"
)

func TestResolveClassicAndBlockThemes(t *testing.T) {
	classicDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(classicDir, "index.php"), []byte("<?php echo 'idx';"), 0o644)
	_ = os.WriteFile(filepath.Join(classicDir, "single.php"), []byte("<?php echo 'single';"), 0o644)
	_ = os.WriteFile(filepath.Join(classicDir, "page.php"), []byte("<?php echo 'page';"), 0o644)

	qSingle := &query.WPQuery{
		IsSingle: true,
		Posts:    []query.Post{{PostType: "post", PostName: "hello"}},
	}
	res := Resolve(classicDir, qSingle)
	if res.Kind != "php" || res.RelPath != "single.php" {
		t.Fatalf("expected single.php, got %#v", res)
	}

	// Block theme
	blockDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(blockDir, "templates"), 0o755)
	_ = os.WriteFile(filepath.Join(blockDir, "templates", "index.html"), []byte("<!-- wp:paragraph --><p>hi</p><!-- /wp:paragraph -->"), 0o644)
	_ = os.WriteFile(filepath.Join(blockDir, "templates", "404.html"), []byte("not found"), 0o644)

	res404 := Resolve(blockDir, &query.WPQuery{Is404: true})
	if res404.Kind != "block" || !res404.IsBlock || res404.RelPath != "templates/404.html" {
		t.Fatalf("expected templates/404.html, got %#v", res404)
	}
}

func TestThemeJSONGlobalStylesCSS(t *testing.T) {
	dir := t.TempDir()
	raw := `{
		"version": 3,
		"settings": {
			"layout": { "contentSize": "720px", "wideSize": "1200px" },
			"color": {
				"palette": [
					{ "slug": "primary", "color": "#2563eb", "name": "Primary" }
				]
			},
			"typography": {
				"fontSizes": [
					{ "slug": "large", "size": "1.5rem", "name": "Large" }
				],
				"fontFamilies": [
					{ "slug": "sans", "fontFamily": "Inter, sans-serif", "name": "Sans" }
				]
			},
			"spacing": {
				"spacingSizes": [
					{ "slug": "40", "size": "1rem", "name": "Medium" }
				]
			}
		},
		"styles": {
			"color": { "background": "#ffffff", "text": "#111827" },
			"typography": { "fontFamily": "var(--wp--preset--font-family--sans)", "fontSize": "16px" }
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(raw), 0o644); err != nil {
		t.Fatalf("write theme.json: %v", err)
	}
	tj, err := LoadThemeJSON(dir)
	if err != nil {
		t.Fatalf("LoadThemeJSON: %v", err)
	}
	css := tj.GenerateGlobalStylesCSS()
	for _, want := range []string{
		"--wp--preset--color--primary: #2563eb;",
		".has-primary-color { color: var(--wp--preset--color--primary) !important; }",
		".has-primary-background-color { background-color: var(--wp--preset--color--primary) !important; }",
		"--wp--preset--font-size--large: 1.5rem;",
		".has-large-font-size { font-size: var(--wp--preset--font-size--large) !important; }",
		"--wp--preset--font-family--sans: Inter, sans-serif;",
		"--wp--preset--spacing--40: 1rem;",
		"--wp--style--global--content-size: 720px;",
		"background-color: #ffffff;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("missing %q in generated CSS:\n%s", want, css)
		}
	}
}
