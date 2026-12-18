package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVersionSyncAcrossRepository guarantees that VERSION, internal/version/version.go,
// and web/admin/package.json never drift out of sync. Always bump via `go run ./cmd/gopress-release bump ...`.
func TestVersionSyncAcrossRepository(t *testing.T) {
	root := filepath.Join("..", "..")

	rawVer, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatalf("read root VERSION file: %v", err)
	}
	fileVer := strings.TrimSpace(string(rawVer))
	if fileVer == "" {
		t.Fatalf("root VERSION file is empty")
	}
	if Version != fileVer {
		t.Fatalf("internal/version.Version (%q) != root VERSION (%q); run `go run ./cmd/gopress-release bump %s`", Version, fileVer, fileVer)
	}

	rawPkg, err := os.ReadFile(filepath.Join(root, "web", "admin", "package.json"))
	if err != nil {
		t.Fatalf("read web/admin/package.json: %v", err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rawPkg, &pkg); err != nil {
		t.Fatalf("parse web/admin/package.json: %v", err)
	}
	if pkg.Version != fileVer {
		t.Fatalf("web/admin/package.json version (%q) != root VERSION (%q); run `go run ./cmd/gopress-release bump %s`", pkg.Version, fileVer, fileVer)
	}

	info := Current()
	if info.Tag != "v"+fileVer {
		t.Fatalf("expected Tag %q, got %q", "v"+fileVer, info.Tag)
	}
	if info.GoVersion == "" || info.Platform == "" {
		t.Fatalf("expected runtime metadata in Info, got %+v", info)
	}
}
