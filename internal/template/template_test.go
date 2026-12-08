package template

import (
	"os"
	"path/filepath"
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
