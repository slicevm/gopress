package runtime

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverModulesAndOCapHostRPCGuard(t *testing.T) {
	tmp := t.TempDir()
	plugDir := filepath.Join(tmp, "plugins", "tiny-plugin")
	if err := os.MkdirAll(filepath.Join(plugDir, "ts", "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(plugDir, "plugin.cas"), []byte("fake-cas"), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "ts", "mods", "tiny.ts"), []byte("export function register() {}"), 0o644)
	man := ModuleManifest{
		Slug:      "tiny-plugin",
		Kind:      "plugin",
		Name:      "Tiny Plugin",
		EntryFile: "tiny-plugin/tiny.php",
		CASFile:   "plugin.cas",
		TSDir:     "ts",
		OCap: ModuleOCap{
			AllowNet:     []string{},
			FuelLimit:    50_000_000,
			MemoryMB:     128,
			AllowDBWrite: false,
			AllowMail:    false,
		},
	}
	raw, _ := json.Marshal(man)
	_ = os.WriteFile(filepath.Join(plugDir, "manifest.json"), raw, 0o644)

	plugins, themes := DiscoverModules(tmp)
	if len(plugins) != 1 || len(themes) != 0 {
		t.Fatalf("expected 1 plugin and 0 themes, got %d/%d", len(plugins), len(themes))
	}
	if plugins[0].Slug != "tiny-plugin" || plugins[0].OCap.MemoryMB != 128 {
		t.Fatalf("unexpected manifest: %+v", plugins[0])
	}

	tsFiles, err := ListModuleTSFiles(plugDir)
	if err != nil || len(tsFiles) != 1 || tsFiles[0] != "tiny.ts" {
		t.Fatalf("unexpected ts files: %v (%v)", tsFiles, err)
	}

	// Verify Host RPC OCap guard blocks wp_mail and update_option when AllowMail/AllowDBWrite are false!
	inst := &SliceInstance{Manifest: plugins[0], token: "secret-tok-123456"}
	mgr := &SandboxManager{
		byToken: map[string]*SliceInstance{"secret-tok-123456": inst},
	}

	for _, op := range []string{"wp_mail", "update_option"} {
		body, _ := json.Marshal(map[string]any{"op": op, "params": map[string]any{}})
		req := httptest.NewRequest(http.MethodPost, "/host-rpc", bytes.NewReader(body))
		req.Header.Set("X-GoPress-Token", "secret-tok-123456")
		rec := httptest.NewRecorder()
		mgr.handleHostRPC(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 JSON error for %s, got %d", op, rec.Code)
		}
		if !bytes.Contains(rec.Body.Bytes(), []byte("ocap denied")) {
			t.Fatalf("expected OCap denial for %s, got: %s", op, rec.Body.String())
		}
	}
}
