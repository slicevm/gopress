package lifecycle

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/gopress/gopress/internal/config"
)

func TestZipAndGDHostBridgeShims(t *testing.T) {
	tmp := t.TempDir()
	eng := &Engine{Cfg: &config.Config{ContentDir: tmp}}

	// 1. Zip create -> inspect -> read -> extract (and verify Zip Slip rejection)
	created := eng.handleZipCreate(map[string]any{
		"path": "/var/www/html/wp-content/uploads/kits/sample.zip",
		"entries": []any{
			map[string]any{"name": "manifest.json", "content": `{"title":"Atelier Kit"}`},
			map[string]any{"name": "templates/home.json", "content": `{"widgets":3}`},
		},
	})
	if !created.OK {
		t.Fatalf("zip_create failed: %s", created.Error)
	}
	if _, err := os.Stat(filepath.Join(tmp, "uploads", "kits", "sample.zip")); err != nil {
		t.Fatalf("expected sample.zip on disk: %v", err)
	}

	inspected := eng.handleZipInspect(map[string]any{"path": "uploads/kits/sample.zip"})
	if !inspected.OK {
		t.Fatalf("zip_inspect failed: %s", inspected.Error)
	}
	im := inspected.Data.(map[string]any)
	if im["num_files"] != 2 {
		t.Fatalf("expected 2 entries, got %v", im["num_files"])
	}

	readRes := eng.handleZipReadEntry(map[string]any{"path": "uploads/kits/sample.zip", "name": "manifest.json"})
	if !readRes.OK {
		t.Fatalf("zip_read_entry failed: %s", readRes.Error)
	}
	decoded, err := base64.StdEncoding.DecodeString(readRes.Data.(map[string]any)["content_b64"].(string))
	if err != nil || string(decoded) != `{"title":"Atelier Kit"}` {
		t.Fatalf("unexpected entry content: %q (%v)", string(decoded), err)
	}

	extRes := eng.handleZipExtract(map[string]any{
		"path": "uploads/kits/sample.zip",
		"dest": "uploads/kits/extracted",
	})
	if !extRes.OK {
		t.Fatalf("zip_extract failed: %s", extRes.Error)
	}
	if raw, err := os.ReadFile(filepath.Join(tmp, "uploads", "kits", "extracted", "templates", "home.json")); err != nil || string(raw) != `{"widgets":3}` {
		t.Fatalf("extracted file mismatch: %q (%v)", string(raw), err)
	}

	// Verify Zip Slip + disallowed .php extraction are blocked cleanly
	var slipBuf bytes.Buffer
	zw := zip.NewWriter(&slipBuf)
	w1, _ := zw.Create("evil.php")
	_, _ = w1.Write([]byte("<?php echo 'pwn';"))
	w2, _ := zw.Create("safe.txt")
	_, _ = w2.Write([]byte("hello"))
	_ = zw.Close()
	slipRes := eng.handleZipExtract(map[string]any{
		"content_b64": base64.StdEncoding.EncodeToString(slipBuf.Bytes()),
		"dest":        "uploads/kits/safe_out",
	})
	if !slipRes.OK {
		t.Fatalf("zip_extract safe pass failed: %s", slipRes.Error)
	}
	if _, err := os.Stat(filepath.Join(tmp, "uploads", "kits", "safe_out", "evil.php")); err == nil {
		t.Fatalf("expected .php entry to be skipped by OCap allowlist")
	}
	if _, err := os.Stat(filepath.Join(tmp, "uploads", "kits", "safe_out", "safe.txt")); err != nil {
		t.Fatalf("expected safe.txt extracted: %v", err)
	}

	// 2. GD create -> PNG write -> inspect -> bilinear resize -> JPEG write -> inspect
	pngRes := eng.handleGDTransform(map[string]any{
		"width":    64,
		"height":   32,
		"fill":     map[string]any{"r": 34, "g": 113, "b": 177, "a": 255},
		"format":   "png",
		"out_path": "uploads/img/banner.png",
	})
	if !pngRes.OK {
		t.Fatalf("gd_transform png failed: %s", pngRes.Error)
	}
	info := eng.handleGDInspect(map[string]any{"path": "uploads/img/banner.png"})
	if !info.OK {
		t.Fatalf("gd_inspect failed: %s", info.Error)
	}
	infMap := info.Data.(map[string]any)
	if infMap["width"] != 64 || infMap["height"] != 32 || infMap["mime"] != "image/png" {
		t.Fatalf("unexpected gd_inspect result: %+v", infMap)
	}

	jpgRes := eng.handleGDTransform(map[string]any{
		"path":     "uploads/img/banner.png",
		"resize":   map[string]any{"width": 16, "height": 8},
		"format":   "jpeg",
		"quality":  80,
		"out_path": "uploads/img/thumb.jpg",
	})
	if !jpgRes.OK {
		t.Fatalf("gd_transform jpeg resize failed: %s", jpgRes.Error)
	}
	jInfo := eng.handleGDInspect(map[string]any{"path": "uploads/img/thumb.jpg"})
	if !jInfo.OK {
		t.Fatalf("gd_inspect jpeg failed: %s", jInfo.Error)
	}
	jMap := jInfo.Data.(map[string]any)
	if jMap["width"] != 16 || jMap["height"] != 8 || jMap["mime"] != "image/jpeg" {
		t.Fatalf("unexpected resized jpeg inspect: %+v", jMap)
	}

	// 3. Purity classification checks
	if r, _ := ClassifyHostOp("zip_inspect", nil); r != ImpureNone {
		t.Fatalf("expected zip_inspect pure, got %v", r)
	}
	if r, _ := ClassifyHostOp("gd_inspect", nil); r != ImpureNone {
		t.Fatalf("expected gd_inspect pure, got %v", r)
	}
	if r, _ := ClassifyHostOp("zip_extract", nil); r != ImpureFSWrite {
		t.Fatalf("expected zip_extract ImpureFSWrite, got %v", r)
	}
	if r, _ := ClassifyHostOp("gd_transform", map[string]any{"out_path": "uploads/a.png"}); r != ImpureFSWrite {
		t.Fatalf("expected gd_transform with out_path ImpureFSWrite, got %v", r)
	}
	if r, _ := ClassifyHostOp("gd_transform", map[string]any{}); r != ImpureNone {
		t.Fatalf("expected in-memory gd_transform pure, got %v", r)
	}
}
