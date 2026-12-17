package packer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	gpruntime "github.com/gopress/gopress/internal/runtime"
)

var sharedRuntimeMu sync.Mutex

// SharedRuntimeCASName is the single precompiled SliceVM runtime archive shared across
// all plugins and themes in a bundle directory via read-only OS mmap pages.
const SharedRuntimeCASName = "gopress-runtime.cas"

// EnsureSharedRuntimeCAS builds (or reuses via content-hash cache) ONE single shared
// `gopress-runtime.cas` containing php-rt, wp-sdk, and the universal GoPress SliceVM host worker.
// When esbuild is available, all 22 runtime TS files are pre-bundled into 1 single module blob
// (~1.5 MB instead of 22 x ~240 KB = 5.4 MB per plugin!), eliminating per-plugin SDK duplication.
func EnsureSharedRuntimeCAS(ctx context.Context, repoRoot, bundleDir, sliceBin string) (casPath, casSHA string, casBytes int64, err error) {
	sharedRuntimeMu.Lock()
	defer sharedRuntimeMu.Unlock()

	if err = os.MkdirAll(bundleDir, 0o755); err != nil {
		return "", "", 0, err
	}
	casPath = filepath.Join(bundleDir, SharedRuntimeCASName)
	hashFile := filepath.Join(bundleDir, "gopress-runtime.src.sha256")

	srcHash, err := hashRuntimeSources(repoRoot)
	if err != nil {
		return "", "", 0, fmt.Errorf("shared runtime: hash sources: %w", err)
	}
	_, sliceVer := gpruntime.SliceVersion(sliceBin)
	srcHash = srcHash + "|2blob|" + sliceVer
	if prevHash, err := os.ReadFile(hashFile); err == nil && strings.TrimSpace(string(prevHash)) == srcHash {
		if st, statErr := os.Stat(casPath); statErr == nil && st.Size() > 0 {
			sz, sha := fileStatsSHA(casPath)
			return casPath, sha, sz, nil
		}
	}

	stageDir := filepath.Join(bundleDir, ".shared-rt-stage")
	_ = os.RemoveAll(stageDir)
	if err = os.MkdirAll(stageDir, 0o755); err != nil {
		return "", "", 0, err
	}
	defer os.RemoveAll(stageDir)

	entryTS := filepath.Join(repoRoot, "runtime", "worker", "shared_host.ts")
	bundled := false
	if esb := findEsbuild(repoRoot); esb != "" {
		rtFile := filepath.Join(stageDir, "runtime.ts")
		cmd := exec.CommandContext(ctx, esb,
			entryTS,
			"--bundle",
			"--format=esm",
			"--target=es2022",
			"--platform=neutral",
			"--main-fields=module,main",
			"--outfile="+rtFile,
		)
		if out, bErr := cmd.CombinedOutput(); bErr == nil {
			shim := "import host from \"./runtime.ts\";\nexport default host;\n"
			if wErr := os.WriteFile(filepath.Join(stageDir, "index.ts"), []byte(shim), 0o644); wErr == nil {
				bundled = true
			}
		} else {
			_ = os.Remove(rtFile)
			_ = out
		}
	}

	if !bundled {
		if err = copyRuntimeModules(repoRoot, stageDir); err != nil {
			return "", "", 0, fmt.Errorf("shared runtime: copy fallback runtime: %w", err)
		}
		shim := "import host from \"./runtime/worker/shared_host.ts\";\nexport default host;\n"
		if err = os.WriteFile(filepath.Join(stageDir, "index.ts"), []byte(shim), 0o644); err != nil {
			return "", "", 0, err
		}
	}

	if _, err = gpruntime.PackCAS(ctx, stageDir, casPath, sliceBin); err != nil {
		return "", "", 0, fmt.Errorf("shared runtime: pack cas: %w", err)
	}
	_ = os.WriteFile(hashFile, []byte(srcHash+"\n"), 0o644)
	casBytes, casSHA = fileStatsSHA(casPath)
	return casPath, casSHA, casBytes, nil
}

func findEsbuild(repoRoot string) string {
	binName := "esbuild"
	if runtime.GOOS == "windows" {
		binName = "esbuild.cmd"
	}
	candidates := []string{
		filepath.Join(repoRoot, "web", "admin", "node_modules", ".bin", binName),
		filepath.Join(repoRoot, "node_modules", ".bin", binName),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath(binName); err == nil {
		return p
	}
	return ""
}

func hashRuntimeSources(repoRoot string) (string, error) {
	rtRoot := filepath.Join(repoRoot, "runtime")
	var files []string
	for _, sub := range []string{"php-rt", "wp-sdk", "worker"} {
		dir := filepath.Join(rtRoot, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".ts") {
				files = append(files, filepath.Join(dir, e.Name()))
			}
		}
	}
	sort.Strings(files)
	h := sha256.New()
	if findEsbuild(repoRoot) != "" {
		h.Write([]byte("bundled:esbuild:v1\n"))
	} else {
		h.Write([]byte("bundled:raw:v1\n"))
	}
	for _, f := range files {
		rel, _ := filepath.Rel(rtRoot, f)
		h.Write([]byte(filepath.ToSlash(rel) + "\x00"))
		raw, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		h.Write(raw)
		h.Write([]byte("\x00"))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
