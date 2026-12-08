package packer

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/security"
)

const (
	MaxPluginZipBytes     = 25 << 20 // 25 MB upload limit
	MaxPluginExtractBytes = 64 << 20 // 64 MB decompressed zip-bomb protection
)

// InstallPluginZip safely extracts an uploaded standard WordPress plugin .zip (with strict zip-slip
// and zip-bomb guards), auto-detects the plugin slug and main PHP header entry file, transpiles it
// into `<bundleDir>/plugins/<slug>/ts/`, and packs standalone `<bundleDir>/plugins/<slug>/plugin.cas`.
func InstallPluginZip(ctx context.Context, repoRoot, bundleDir, zipFilename string, zipBytes []byte, sliceBin string) (*ModuleManifest, error) {
	if len(zipBytes) == 0 {
		return nil, errors.New("zip installer: empty upload")
	}
	if len(zipBytes) > MaxPluginZipBytes {
		return nil, fmt.Errorf("zip installer: archive exceeds %d MB limit", MaxPluginZipBytes/(1<<20))
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("zip installer: invalid zip archive: %w", err)
	}

	// Determine slug from top-level folder or filename
	slug := detectZipSlug(zr, zipFilename)
	if slug == "" {
		return nil, errors.New("zip installer: could not derive valid plugin slug")
	}

	srcDir := filepath.Join(bundleDir, "sources", "plugins", slug)
	_ = os.RemoveAll(srcDir)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return nil, err
	}

	// Strip common top-level directory prefix if all entries live inside `<folder>/...`
	commonPrefix := detectCommonTopDir(zr)

	var totalExtracted int64
	for _, f := range zr.File {
		rel := strings.TrimPrefix(filepath.ToSlash(f.Name), "/")
		if commonPrefix != "" {
			rel = strings.TrimPrefix(rel, commonPrefix)
		}
		if rel == "" || strings.HasPrefix(rel, "__MACOSX/") || strings.Contains(rel, "..") {
			continue
		}
		dst, err := security.SafeJoin(srcDir, rel)
		if err != nil {
			return nil, fmt.Errorf("zip installer: blocked zip-slip path %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(dst, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, MaxPluginExtractBytes-totalExtracted+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		totalExtracted += int64(len(data))
		if totalExtracted > MaxPluginExtractBytes {
			_ = os.RemoveAll(srcDir)
			return nil, errors.New("zip installer: decompressed content exceeds 64 MB safety cap")
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return nil, err
		}
	}

	// Auto-detect main WordPress plugin entry file (`Plugin Name:` header in top-level .php)
	entryRel, err := detectPluginEntryFile(srcDir, slug)
	if err != nil {
		return nil, err
	}

	man, _, err := BuildPluginModule(ctx, repoRoot, bundleDir, PluginSpec{
		Slug:     slug,
		Source:   srcDir,
		EntryRel: entryRel,
	}, sliceBin)
	if err != nil {
		return nil, err
	}
	return man, nil
}

func detectCommonTopDir(zr *zip.Reader) string {
	top := ""
	for _, f := range zr.File {
		name := strings.TrimPrefix(filepath.ToSlash(f.Name), "/")
		if name == "" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		slash := strings.IndexByte(name, '/')
		if slash <= 0 {
			return "" // file at archive root
		}
		prefix := name[:slash+1]
		if top == "" {
			top = prefix
		} else if top != prefix {
			return ""
		}
	}
	return top
}

func detectZipSlug(zr *zip.Reader, zipFilename string) string {
	if top := detectCommonTopDir(zr); top != "" {
		return content.SanitizeTitle(strings.TrimSuffix(top, "/"))
	}
	base := strings.TrimSuffix(filepath.Base(zipFilename), filepath.Ext(zipFilename))
	return content.SanitizeTitle(base)
}

func detectPluginEntryFile(dir, slug string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var fallbackPHP string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".php") {
			continue
		}
		if fallbackPHP == "" {
			fallbackPHP = e.Name()
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		head := string(raw)
		if len(head) > 8192 {
			head = head[:8192]
		}
		if strings.Contains(strings.ToLower(head), "plugin name:") {
			return e.Name(), nil
		}
	}
	if fallbackPHP != "" {
		return fallbackPHP, nil
	}
	return "", fmt.Errorf("zip installer: no top-level .php plugin entry found for %q", slug)
}
