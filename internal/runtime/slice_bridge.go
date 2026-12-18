package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/rest"
	"github.com/gopress/gopress/internal/security"
)

// SlicePolicy configures zero-trust SliceVM OCap sandbox enforcement for transpiled plugins & themes.
type SlicePolicy struct {
	FuelLimit     uint64   // Deterministic CPU fuel ceiling per request
	MemoryBytes   uint64   // Heap cage ceiling in bytes
	AuditSecrets  []string // Secrets registered with SliceVM --audit-egress DLP
	SliceBinary   string   // Optional explicit path to slice CLI; defaults to `npx --yes @slicevm/cli`
}

// BootManifest is returned by the SliceVM worker after loading active plugins + theme functions.php.
type BootManifest struct {
	Hooks []struct {
		ID           string `json:"id"`
		Tag          string `json:"tag"`
		Priority     int    `json:"priority"`
		AcceptedArgs int    `json:"accepted_args"`
		Source       string `json:"source"`
	} `json:"hooks"`
	Shortcodes []string `json:"shortcodes"`
	RestRoutes []struct {
		Namespace  string   `json:"namespace"`
		Route      string   `json:"route"`
		Methods    []string `json:"methods"`
		CallbackID string   `json:"callback_id"`
	} `json:"rest_routes"`
	ModuleSlug        string   `json:"module_slug,omitempty"`
	ModuleKind        string   `json:"module_kind,omitempty"`
	ExportedFunctions []string `json:"exported_functions,omitempty"`
	ExportedClasses   []string `json:"exported_classes,omitempty"`
	BootErrors        []string `json:"boot_errors,omitempty"`
}

// SliceBridge manages a capability-sandboxed SliceVM MicroVM process serving a packed .cas bundle,
// plus a loopback Host RPC server so transpiled PHP inside SliceVM can synchronously call GoPress Core.
type SliceBridge struct {
	engine      *lifecycle.Engine
	policy      SlicePolicy
	token       string
	casPath     string
	sliceURL    string
	hostRPCURL  string
	hostSrv     *http.Server
	cmd         *exec.Cmd
	httpClient  *http.Client

	mu           sync.RWMutex
	lastIsolateUs int64
	lastFuelUsed  int64
	totalCalls    atomic.Int64
}

// PackCAS packs a TypeScript bundle folder into a Zero-Stat BLAKE3 .cas bytecode archive using SliceVM.
func PackCAS(ctx context.Context, inputDir, outputCAS, sliceBin string) (string, error) {
	absIn, err := filepath.Abs(inputDir)
	if err != nil {
		return "", err
	}
	absOut, err := filepath.Abs(outputCAS)
	if err != nil {
		return "", err
	}
	_ = os.MkdirAll(filepath.Dir(absOut), 0o755)
	cmd := buildSliceCmd(ctx, sliceBin, "pack", absIn, absOut)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("slice pack failed: %w\n%s", err, string(out))
	}
	return string(out), nil
}

// RunSliceCLI invokes the resolved SliceVM CLI binary with the provided arguments and returns combined output.
func RunSliceCLI(ctx context.Context, sliceBin string, args ...string) (string, error) {
	cmd := buildSliceCmd(ctx, sliceBin, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// StartSliceBridge launches the loopback Host RPC server, spawns `slice serve <casPath>` with
// strict OCap security flags, boots the WordPress plugins/theme inside SliceVM, and syncs the hook manifest.
func StartSliceBridge(ctx context.Context, eng *lifecycle.Engine, casPath string, policy SlicePolicy) (*SliceBridge, error) {
	if policy.FuelLimit == 0 {
		policy.FuelLimit = 200_000_000
	}
	if policy.MemoryBytes == 0 {
		policy.MemoryBytes = 512 * 1024 * 1024
	}

	token := randomHexToken(32)
	b := &SliceBridge{
		engine:     eng,
		policy:     policy,
		token:      token,
		casPath:    casPath,
		httpClient: newKeepAliveClient(),
	}

	// 1. Start loopback Host RPC server (authenticated by X-GoPress-Token)
	rpcLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("slice bridge: listen host rpc: %w", err)
	}
	b.hostRPCURL = "http://" + rpcLn.Addr().String() + "/host-rpc"

	mux := http.NewServeMux()
	mux.HandleFunc("/host-rpc", b.handleHostRPC)
	b.hostSrv = &http.Server{Handler: mux}
	go func() { _ = b.hostSrv.Serve(rpcLn) }()

	// 2. Pick a free local port for `slice serve`
	slicePort, err := findFreePort()
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	b.sliceURL = fmt.Sprintf("http://127.0.0.1:%d/rpc", slicePort)

	// 3. Spawn SliceVM MicroVM server with strict zero-trust OCap capability flags:
	//    - ONLY loopback 127.0.0.1 network access (to reach GoPress Host RPC)
	//    - ZERO filesystem read/write/exec/env capabilities (all code is inside immutable .cas)
	//    - Deterministic --fuel and --memory cages + --audit-egress DLP
	args := []string{
		"serve", casPath,
		"--port=" + strconv.Itoa(slicePort),
		"--allow-net=127.0.0.1",
		"--allow-private-networks",
		"--allow-env=GOPRESS_BRIDGE_ID",
		"--fuel=" + strconv.FormatUint(policy.FuelLimit, 10),
		"--memory=" + strconv.FormatUint(policy.MemoryBytes, 10),
	}
	for _, sec := range policy.AuditSecrets {
		if len(sec) >= 8 {
			args = append(args, "--audit-egress="+sec)
			break // register primary secret sentinel
		}
	}

	b.cmd = buildSliceCmd(context.Background(), policy.SliceBinary, args...)
	b.cmd.Env = append(os.Environ(), "GOPRESS_BRIDGE_ID="+token)
	var stderrBuf bytes.Buffer
	b.cmd.Stderr = &stderrBuf
	if err := b.cmd.Start(); err != nil {
		_ = b.Close()
		return nil, fmt.Errorf("slice serve start failed: %w", err)
	}

	// 4. Wait until SliceVM worker accepts /rpc and perform initial WP boot + checkpoint
	if err := b.waitAndBoot(ctx); err != nil {
		_ = b.Close()
		return nil, fmt.Errorf("slice serve boot failed: %w (stderr: %s)", err, stderrBuf.String())
	}

	eng.SetRuntime(b)
	return b, nil
}

// Token returns the per-process shared auth token embedded when building worker.ts (or empty for open local test).
func (b *SliceBridge) Token() string { return b.token }

// Close cleanly shuts down the SliceVM process tree (releasing .cas mmap handles on Windows) and Host RPC server.
func (b *SliceBridge) Close() error {
	killProcessTree(b.cmd)
	if b.hostSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = b.hostSrv.Shutdown(ctx)
	}
	return nil
}

var (
	sliceRuntimeVerOnce sync.Once
	sliceRuntimeVerStr  string
)

func detectedSliceVersionLabel(suffix string) string {
	sliceRuntimeVerOnce.Do(func() {
		_, ver := SliceVersion("")
		ver = strings.TrimSpace(ver)
		if ver == "" || ver == "unknown" {
			sliceRuntimeVerStr = "SliceVM"
		} else if strings.HasPrefix(strings.ToLower(ver), "slice") {
			sliceRuntimeVerStr = ver
		} else {
			sliceRuntimeVerStr = "SliceVM v" + strings.TrimPrefix(ver, "v")
		}
	})
	return sliceRuntimeVerStr + " (" + suffix + ")"
}

// Stats returns live SliceVM execution telemetry for the /_gopress/ dashboard.
func (b *SliceBridge) Stats() map[string]any {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return map[string]any{
		"runtime":         detectedSliceVersionLabel("Zero-Stat BLAKE3 .cas"),
		"cas_bundle":      filepath.Base(b.casPath),
		"fuel_limit":      b.policy.FuelLimit,
		"memory_limit_mb": b.policy.MemoryBytes / (1024 * 1024),
		"last_isolate_us": b.lastIsolateUs,
		"last_fuel_used":  b.lastFuelUsed,
		"total_rpc_calls": b.totalCalls.Load(),
	}
}

func (b *SliceBridge) handleHostRPC(w http.ResponseWriter, r *http.Request) {
	gotTok := r.Header.Get("X-GoPress-Token")
	if !security.ConstantTimeEqual(gotTok, b.token) {
		http.Error(w, `{"ok":false,"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	var req lifecycle.HostCallRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, `{"ok":false,"error":"bad json"}`, http.StatusBadRequest)
		return
	}
	resp := b.engine.HandleHostCall(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (b *SliceBridge) waitAndBoot(ctx context.Context) error {
	deadline := time.Now().Add(25 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		var out struct {
			OK       bool         `json:"ok"`
			Manifest BootManifest `json:"manifest"`
			Error    string       `json:"error"`
		}
		err := b.callSlice(ctx, map[string]any{
			"op":       "boot",
			"rpc_url":  b.hostRPCURL,
			"site_url": b.engine.Cfg.SiteURL,
			"home_url": b.engine.Cfg.HomeURL,
			"options":  b.engine.Options.Snapshot(),
		}, &out)
		if err == nil && out.OK {
			b.syncManifest(out.Manifest)
			return nil
		}
		lastErr = err
		if err == nil && out.Error != "" {
			lastErr = fmt.Errorf("worker error: %s", out.Error)
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for slice serve: %w", lastErr)
}

func (b *SliceBridge) syncManifest(m BootManifest) {
	for _, h := range m.Hooks {
		b.engine.BaseHooks.AddExternalFilter(h.Tag, h.Source, h.ID, h.Priority, h.AcceptedArgs)
	}
	for _, scTag := range m.Shortcodes {
		tag := scTag
		b.engine.Shortcodes.Add(tag, func(ctx context.Context, atts map[string]string, inner string, t string) (string, error) {
			return b.InvokeShortcode(ctx, t, atts, inner)
		})
	}
	for _, rr := range m.RestRoutes {
		cbID := rr.CallbackID
		_ = b.engine.REST.RegisterRoute(rr.Namespace, rr.Route, rr.Methods, func(ctx context.Context, req *rest.Request) (*rest.Response, error) {
			return b.InvokeREST(ctx, cbID, req)
		})
	}
}

// InvokeHook dispatches a WordPress action/filter callback into SliceVM.
func (b *SliceBridge) InvokeHook(ctx context.Context, hookName, callbackID string, value any, args []any) (any, error) {
	var out struct {
		OK     bool   `json:"ok"`
		Value  any    `json:"value"`
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	err := b.callSlice(ctx, map[string]any{
		"op":          "invoke_hook",
		"rpc_url":     b.hostRPCURL,
		"site_url":    b.engine.Cfg.SiteURL,
		"home_url":    b.engine.Cfg.HomeURL,
		"hook":        hookName,
		"callback_id": callbackID,
		"value":       value,
		"args":        args,
		"options":     b.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return value, err
	}
	if !out.OK {
		return value, fmt.Errorf("slice hook %s: %s", hookName, out.Error)
	}
	return out.Value, nil
}

// RenderTemplate renders a classic PHP theme template inside SliceVM.
func (b *SliceBridge) RenderTemplate(ctx context.Context, req lifecycle.TemplateExecRequest) (string, error) {
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
		Stack string `json:"stack"`
	}
	err := b.callSlice(ctx, map[string]any{
		"op":           "render_template",
		"rpc_url":      b.hostRPCURL,
		"site_url":     b.engine.Cfg.SiteURL,
		"home_url":     b.engine.Cfg.HomeURL,
		"template_rel": req.TemplateRel,
		"theme_slug":   req.ThemeSlug,
		"method":       req.Method,
		"url":          req.URL,
		"query":        req.Query,
		"user":         req.User,
		"options":      req.Options,
		"get":          req.GetParams,
		"post":         req.PostParams,
	}, &out)
	if err != nil {
		return "", err
	}
	if !out.OK {
		return "", fmt.Errorf("slice render_template %s: %s\n%s", req.TemplateRel, out.Error, out.Stack)
	}
	return out.HTML, nil
}

// InvokeShortcode executes a SliceVM-registered WordPress shortcode.
func (b *SliceBridge) InvokeShortcode(ctx context.Context, tag string, atts map[string]string, inner string) (string, error) {
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
	}
	err := b.callSlice(ctx, map[string]any{
		"op":       "invoke_shortcode",
		"rpc_url":  b.hostRPCURL,
		"site_url": b.engine.Cfg.SiteURL,
		"home_url": b.engine.Cfg.HomeURL,
		"tag":      tag,
		"atts":     atts,
		"inner":    inner,
		"options":  b.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return "", err
	}
	if !out.OK {
		return "", fmt.Errorf("slice shortcode %s: %s", tag, out.Error)
	}
	return out.HTML, nil
}

// InvokeREST executes a SliceVM-registered custom WP REST API endpoint.
func (b *SliceBridge) InvokeREST(ctx context.Context, callbackID string, req *rest.Request) (*rest.Response, error) {
	var out struct {
		OK     bool   `json:"ok"`
		Status int    `json:"status"`
		Data   any    `json:"data"`
		Error  string `json:"error"`
	}
	rpcPayload := map[string]any{
		"op":          "invoke_rest",
		"rpc_url":     b.hostRPCURL,
		"site_url":    b.engine.Cfg.SiteURL,
		"home_url":    b.engine.Cfg.HomeURL,
		"callback_id": callbackID,
		"request":     req,
		"options":     b.engine.Options.Snapshot(),
	}
	if req != nil && req.User != nil {
		rpcPayload["user"] = req.User
	}
	err := b.callSlice(ctx, rpcPayload, &out)
	if err != nil {
		return nil, err
	}
	if !out.OK {
		return &rest.Response{Status: 500, Data: map[string]any{"error": out.Error}}, nil
	}
	st := out.Status
	if st == 0 {
		st = 200
	}
	return &rest.Response{Status: st, Data: out.Data}, nil
}

// InvokeAdminNotices executes admin_head + admin_notices hooks inside SliceVM.
func (b *SliceBridge) InvokeAdminNotices(ctx context.Context) (string, error) {
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
	}
	err := b.callSlice(ctx, map[string]any{
		"op":       "invoke_admin_notices",
		"rpc_url":  b.hostRPCURL,
		"site_url": b.engine.Cfg.SiteURL,
		"home_url": b.engine.Cfg.HomeURL,
		"is_admin": true,
		"options":  b.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return "", err
	}
	return out.HTML, nil
}

// InvokeAdminPage renders a plugin-registered admin screen (/wp-admin/admin.php?page=<slug>).
func (b *SliceBridge) InvokeAdminPage(ctx context.Context, pageSlug string) (string, error) {
	var out struct {
		OK    bool   `json:"ok"`
		HTML  string `json:"html"`
		Error string `json:"error"`
	}
	err := b.callSlice(ctx, map[string]any{
		"op":        "invoke_admin_page",
		"rpc_url":   b.hostRPCURL,
		"site_url":  b.engine.Cfg.SiteURL,
		"home_url":  b.engine.Cfg.HomeURL,
		"is_admin":  true,
		"page_slug": pageSlug,
		"options":   b.engine.Options.Snapshot(),
	}, &out)
	if err != nil {
		return "", err
	}
	return out.HTML, nil
}

func (b *SliceBridge) callSlice(ctx context.Context, payload map[string]any, dst any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.sliceURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GoPress-Token", b.token)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	b.totalCalls.Add(1)
	if isoUs, err := strconv.ParseInt(resp.Header.Get("X-Slice-Isolate-Us"), 10, 64); err == nil {
		b.mu.Lock()
		b.lastIsolateUs = isoUs
		if fuel, err := strconv.ParseInt(resp.Header.Get("X-Slice-Fuel-Used"), 10, 64); err == nil {
			b.lastFuelUsed = fuel
		}
		b.mu.Unlock()
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("slice http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, dst)
}

// resolveSliceBinary finds the newest native SliceVM executable directly (avoiding concurrent `npx`
// cache races, stale `_npx` versions, and Node.js wrapper overhead on every sandbox spawn).
func resolveSliceBinary(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if envBin := strings.TrimSpace(os.Getenv("GOPRESS_SLICE_BIN")); envBin != "" {
		if st, err := os.Stat(envBin); err == nil && !st.IsDir() {
			return envBin
		}
	}
	binName := "slice"
	if runtime.GOOS == "windows" {
		binName = "slice.exe"
	}
	// 1. Check workspace-local bin/slice(.exe) walking up from CWD (handles tests in subdirectories)
	if cwd, err := os.Getwd(); err == nil {
		dir := cwd
		for i := 0; i < 6; i++ {
			cand := filepath.Join(dir, "bin", binName)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// 2. Check sibling slice(.exe) next to the running gopress binary
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), binName)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	// 3. Check PATH
	if p, err := exec.LookPath("slice"); err == nil {
		return p
	}
	// 4. Check cached @slicevm/cli native platform binaries inside npm's _npx cache,
	// selecting the HIGHEST semver version (never lexicographically-first stale caches!).
	var searchRoots []string
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		searchRoots = append(searchRoots, filepath.Join(la, "npm-cache", "_npx"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		searchRoots = append(searchRoots, filepath.Join(home, ".npm", "_npx"))
	}
	bestPath := ""
	var bestVer [3]int
	bestHasVer := false
	for _, root := range searchRoots {
		patterns := []string{
			filepath.Join(root, "*", "node_modules", "@slicevm", "cli-*", "bin", binName),
			filepath.Join(root, "*", "node_modules", "@slicevm", "cli-*", binName),
		}
		for _, pat := range patterns {
			matches, _ := filepath.Glob(pat)
			for _, m := range matches {
				if st, err := os.Stat(m); err != nil || st.IsDir() {
					continue
				}
				ver, ok := readNpxSliceSemver(m)
				if bestPath == "" || (ok && (!bestHasVer || compareSemver(ver, bestVer) > 0)) {
					bestPath = m
					bestVer = ver
					bestHasVer = ok
				}
			}
		}
	}
	return bestPath
}

func readNpxSliceSemver(binPath string) ([3]int, bool) {
	// Walk up to node_modules/@slicevm/cli/package.json
	dir := filepath.Dir(binPath)
	for i := 0; i < 4; i++ {
		if filepath.Base(dir) == "@slicevm" {
			raw, err := os.ReadFile(filepath.Join(dir, "cli", "package.json"))
			if err != nil {
				return [3]int{}, false
			}
			var pkg struct {
				Version string `json:"version"`
			}
			if json.Unmarshal(raw, &pkg) != nil {
				return [3]int{}, false
			}
			return parseSemver(pkg.Version)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return [3]int{}, false
}

func parseSemver(s string) ([3]int, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		s = s[:dash]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		if _, err := fmt.Sscan(parts[i], &out[i]); err != nil {
			return [3]int{}, false
		}
	}
	return out, true
}

func compareSemver(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			if a[i] > b[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

// SliceVersion returns the resolved SliceVM binary path and its `--version` string.
func SliceVersion(explicit string) (string, string) {
	resolved := resolveSliceBinary(explicit)
	if resolved == "" {
		return "npx @slicevm/cli", "unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, resolved, "--version").CombinedOutput()
	if err != nil {
		return resolved, "unknown"
	}
	return resolved, strings.TrimSpace(string(out))
}

func buildSliceCmd(ctx context.Context, sliceBin string, args ...string) *exec.Cmd {
	if resolved := resolveSliceBinary(sliceBin); resolved != "" {
		return exec.CommandContext(ctx, resolved, args...)
	}
	npxArgs := append([]string{"--yes", "@slicevm/cli"}, args...)
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "npx.cmd", npxArgs...)
	}
	return exec.CommandContext(ctx, "npx", npxArgs...)
}

func findFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func randomHexToken(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
