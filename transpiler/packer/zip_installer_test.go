package packer

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestInstallPluginZipRejectsZipSlip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("../../evil.php")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("<?php echo 'hacked';"))
	_ = zw.Close()

	_, err = InstallPluginZip(context.Background(), ".", t.TempDir(), "evil.zip", buf.Bytes(), "")
	if err == nil {
		t.Fatal("expected zip-slip upload to be rejected")
	}
	// Either blocked path or no top-level entry found after skipping '..'
	if !strings.Contains(err.Error(), "zip installer:") {
		t.Fatalf("unexpected error: %v", err)
	}
}
