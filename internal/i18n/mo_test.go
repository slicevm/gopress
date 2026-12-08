package i18n

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMOAndL10nPHPCatalogsAndRTL(t *testing.T) {
	// 1. Build a real binary GNU gettext .mo file with regular, context, and plural entries
	moBytes := BuildMO(map[string]string{
		"Hello World":             "Bonjour le monde",
		"nav\x04Post":             "Article",
		"%d item\x00%d items":     "%d élément\x00%d éléments",
	})
	dir := t.TempDir()
	moPath := filepath.Join(dir, "my-plugin-fr_FR.mo")
	if err := os.WriteFile(moPath, moBytes, 0o644); err != nil {
		t.Fatalf("write mo: %v", err)
	}

	mgr := NewManager()
	if !mgr.LoadTextDomain("my-plugin", dir, "fr_FR") {
		t.Fatalf("expected LoadTextDomain to find and parse .mo file")
	}
	if got := mgr.Translate("my-plugin", "Hello World"); got != "Bonjour le monde" {
		t.Fatalf("Translate mismatch: got %q", got)
	}
	if got := mgr.TranslateWithContext("my-plugin", "Post", "nav"); got != "Article" {
		t.Fatalf("TranslateWithContext mismatch: got %q", got)
	}
	if got := mgr.TranslatePlural("my-plugin", "%d item", "%d items", 1); got != "%d élément" {
		t.Fatalf("TranslatePlural(1) mismatch: got %q", got)
	}
	if got := mgr.TranslatePlural("my-plugin", "%d item", "%d items", 5); got != "%d éléments" {
		t.Fatalf("TranslatePlural(5) mismatch: got %q", got)
	}
	if dump := mgr.DumpDomain("my-plugin"); len(dump) != 3 {
		t.Fatalf("DumpDomain expected 3 entries, got %d", len(dump))
	}

	// 2. WordPress 6.5+ .l10n.php catalog
	l10nPHP := `<?php return [
		'domain' => 'shop',
		'messages' => [
			'Add to cart' => 'הוסף לסל',
			'It\'s ready' => 'זה מוכן',
		],
	];`
	if err := os.WriteFile(filepath.Join(dir, "shop-he_IL.l10n.php"), []byte(l10nPHP), 0o644); err != nil {
		t.Fatalf("write l10n.php: %v", err)
	}
	if !mgr.LoadTextDomain("shop", dir, "he_IL") {
		t.Fatalf("expected LoadTextDomain to load .l10n.php")
	}
	if got := mgr.Translate("shop", "Add to cart"); got != "הוסף לסל" {
		t.Fatalf("l10n.php Translate mismatch: got %q", got)
	}
	if got := mgr.Translate("shop", "It's ready"); got != "זה מוכן" {
		t.Fatalf("l10n.php escaped quote mismatch: got %q", got)
	}

	// 3. RTL locale detection
	if !IsRTL("he_IL") || !IsRTL("ar") || !IsRTL("fa_IR") || IsRTL("en_US") || IsRTL("fr_FR") {
		t.Fatalf("IsRTL detection failed")
	}
}
