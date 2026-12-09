package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLazyModuleStoreRoundTripAndTamperCheck(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lazy_mods.bin")
	mods := map[string]string{
		"plugins/demo/a.php": "return 1;",
		"plugins/demo/b.php": "const x = 'hello'; return x;",
		"plugins/demo/c.php": "",
	}
	sz, sha, err := WriteLazyModuleArchive(path, mods)
	if err != nil {
		t.Fatalf("WriteLazyModuleArchive: %v", err)
	}
	if sz <= 12 || len(sha) != 64 {
		t.Fatalf("unexpected size=%d sha=%q", sz, sha)
	}

	store, err := OpenLazyModuleStore(path, sha)
	if err != nil {
		t.Fatalf("OpenLazyModuleStore: %v", err)
	}
	defer store.Close()

	for k, want := range mods {
		got, ok := store.Get(k)
		if !ok || got != want {
			t.Fatalf("Get(%q) = (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}
	if _, ok := store.Get("plugins/demo/missing.php"); ok {
		t.Fatal("expected missing key to return false")
	}

	// Verify tamper detection rejects corrupted digest
	if _, err := OpenLazyModuleStore(path, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatal("expected sha256 mismatch error")
	}

	// Verify byte corruption fails SHA check
	raw, _ := os.ReadFile(path)
	raw[0] ^= 0xFF
	_ = os.WriteFile(path, raw, 0o644)
	if _, err := OpenLazyModuleStore(path, sha); err == nil {
		t.Fatal("expected corrupted file to fail sha256 verification")
	}
}
