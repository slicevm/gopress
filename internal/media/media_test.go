package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/query"
)

func TestMediaUploadSecurityAndPNGThumbnail(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	_ = wpdb.InitSQLiteSchema(ctx)

	svc := NewService(query.NewRepo(wpdb), t.TempDir(), "http://localhost:8080")

	// 1. Security: block PHP script disguised as .png
	if _, err := svc.HandleUpload(ctx, 1, "evil.png", strings.NewReader("<?php system($_GET['c']); ?>")); !errors.Is(err, ErrUnsupportedMIME) {
		t.Fatalf("expected ErrUnsupportedMIME for PHP polyglot, got %v", err)
	}

	// 2. Security: block SVG/HTML XSS upload
	if _, err := svc.HandleUpload(ctx, 1, "xss.svg", strings.NewReader("<svg onload=alert(1)></svg>")); !errors.Is(err, ErrUnsupportedMIME) {
		t.Fatalf("expected ErrUnsupportedMIME for SVG XSS, got %v", err)
	}

	// 3. Valid PNG upload succeeds and writes attachment metadata
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	img.Set(0, 0, color.RGBA{R: 56, G: 88, B: 233, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)

	item, err := svc.HandleUpload(ctx, 1, "Hero Banner.png", &buf)
	if err != nil {
		t.Fatalf("valid PNG upload failed: %v", err)
	}
	if item.ID <= 0 || item.Width != 400 || item.Height != 200 || item.MIME != "image/png" {
		t.Fatalf("unexpected uploaded item: %#v", item)
	}

	items, err := svc.List(ctx, 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 media item, got %d err=%v", len(items), err)
	}
}
