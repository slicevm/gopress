package importer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVaultSecurityAndLocalSiteSync(t *testing.T) {
	v := NewVault(5 * time.Minute)
	srcDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(srcDir, "wp-content", "themes", "demo"), 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "wp-content", "themes", "demo", "index.php"), []byte("<?php echo 'hi';"), 0o644)
	_ = os.MkdirAll(filepath.Join(srcDir, "wp-content", "plugins", "hello"), 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "wp-content", "plugins", "hello", "hello.php"), []byte("<?php // hello"), 0o644)

	jobID := v.Put(Credentials{
		Protocol:     "local",
		RemoteWPPath: srcDir,
		FTPPass:      "super_secret_ftp_pw",
		DBPass:       "super_secret_db_pw",
	})

	creds, err := v.Get(jobID)
	if err != nil {
		t.Fatalf("vault get: %v", err)
	}
	inv, err := Inspect(context.Background(), jobID, creds)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if len(inv.ThemesFound) != 1 || inv.ThemesFound[0] != "demo" {
		t.Fatalf("unexpected themes: %v", inv.ThemesFound)
	}
	inv.ActiveTheme = "demo"
	inv.ActivePlugins = []string{"hello/hello.php"}

	staging := t.TempDir()
	syncRes, err := SyncToStaging(context.Background(), jobID, creds, inv, staging)
	if err != nil || syncRes.FilesDownloaded != 2 {
		t.Fatalf("sync failed: res=%#v err=%v", syncRes, err)
	}

	// Verify credential wipe
	v.Wipe(jobID)
	if _, err := v.Get(jobID); err != ErrSessionNotFound {
		t.Fatalf("expected ErrSessionNotFound after wipe, got %v", err)
	}
}
