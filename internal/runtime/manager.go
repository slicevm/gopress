package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/rest"
)

type hookRoute struct {
	moduleSlug string
	callbackID string
	priority   int
}

type hookBatch struct {
	inst        *SliceInstance
	callbackIDs []string
	dynMinPrio  int
	dynMaxPrio  int
	hasDynRange bool
}

type prefixedWriter struct {
	prefix string
	buf    *bytes.Buffer
	mu     *sync.Mutex
}

func (w *prefixedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if s := strings.TrimSpace(string(p)); s != "" {
		log.Printf("%s%s", w.prefix, s)
	}
	return len(p), nil
}

type activeReqEntry struct {
	rc       *lifecycle.RequestContext
	refs     int
	admitted bool
}

// SandboxManager orchestrates a pool of warm, ready-to-run per-plugin and per-theme SliceVM sandboxes,
// each backed by its own .cas archive, saved TS source, and least-privilege OCap policy.
type SandboxManager struct {
	engine     *lifecycle.Engine
	bundleDir  string
	sliceBin   string
	auditSec   []string
	hostRPCURL string
	hostSrv    *http.Server

	routingVer       atomic.Uint64
	admitSem         chan struct{} // Re-entrant top-level concurrency cap (matches MaxReplicas=4, prevents AB-BA deadlocks)
	activeReqMu      sync.Mutex
	activeReqs       map[string]*activeReqEntry // req_id -> ref-counted RequestContext (safe under parallel hook goroutines)
	mu               sync.RWMutex
	instances        map[string]*SliceInstance // key: "plugin:<slug>" or "theme:<slug>" (primary replica)
	pools            map[string]*SandboxPool   // key: "plugin:<slug>" or "theme:<slug>" (1..N replica pool)
	byToken          map[string]*SliceInstance // authenticates incoming Host RPC calls per sandbox
	bySlug           map[string]*SliceInstance // quick lookup by slug
	activeTheme      string
	shortcodeOwner   map[string]*SliceInstance // shortcode tag -> warm owning sandbox
	restOwner        map[string]*SliceInstance // callbackID -> warm owning sandbox
	hookByCB         map[string]*SliceInstance // callbackID -> warm owning sandbox
	hookBatchByCB    map[string]hookBatch      // synthetic batchID -> batched callbacks in one sandbox
	hooksByTag       map[string][]hookRoute    // tag -> ordered cross-sandbox hooks
	fnOwner          map[string]*SliceInstance // lowercase PHP fn name -> warm owning sandbox
	allRemoteFns     []string
	allRemoteClasses []string
	allRemoteHooks   []string
	allShortcodes    []string

	adminMenuCacheVer  uint64
	adminMenuCache     []lifecycle.AdminMenuItem
	adminMenuOwner     map[string]*SliceInstance // menu slug -> owning warm plugin sandbox
	adminFilterSkipVer uint64
	adminFilterSkip    map[string]bool // "slug\x00tag" -> plugin does not listen to admin filter tag

	hotModsMu   sync.RWMutex
	hotLazyMods map[string][]string // slug -> ordered hot VFS paths learned during primary boot/requests
}

func (m *SandboxManager) recordHotLazyMod(slug, vfsPath string) {
	if slug == "" || vfsPath == "" {
		return
	}
	m.hotModsMu.Lock()
	defer m.hotModsMu.Unlock()
	if m.hotLazyMods == nil {
		m.hotLazyMods = make(map[string][]string)
	}
	list := m.hotLazyMods[slug]
	if len(list) >= 1500 {
		return
	}
	for _, p := range list {
		if p == vfsPath {
			return
		}
	}
	m.hotLazyMods[slug] = append(list, vfsPath)
}

func (m *SandboxManager) getHotLazyMods(slug string) []string {
	m.hotModsMu.RLock()
	defer m.hotModsMu.RUnlock()
	src := m.hotLazyMods[slug]
	if len(src) == 0 {
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

// shouldRegisterEngineHook returns true ONLY for top-level WordPress lifecycle, template,
// AJAX, and content hooks dispatched by GoPress Core Engine into sandboxes.
// Internal micro-hooks (option_*, default_option_*, updated_option, gettext, sanitize_*,
// pre_get_posts, rewrite_rules_array, plugin-internal hooks, etc.) execute natively in-process
// inside each sandbox's bridge.hooks without reentrant Host-RPC <-> Sandbox bounces.
func shouldRegisterEngineHook(tag string) bool {
	if strings.HasPrefix(tag, "wp_ajax_") || strings.HasPrefix(tag, "activate_") ||
		strings.HasPrefix(tag, "deactivate_") || strings.HasPrefix(tag, "render_block_") {
		return true
	}
	switch tag {
	case "init", "wp_loaded", "pre_get_posts", "template_redirect", "template_include", "shutdown",
		"wp_head", "wp_footer", "wp_body_open", "wp_enqueue_scripts",
		"the_content", "the_title", "document_title_parts", "pre_get_document_title",
		"document_title_separator", "wp_robots", "body_class", "post_class",
		"admin_menu", "admin_notices", "admin_head":
		return true
	}
	return false
}

// isCrossSandboxHook returns true for WordPress render/plugin/theme extension hooks that bridge
// across sandboxes (otherHooks further restricts propagation strictly to tags listened to by a
// different sandbox), filtering out high-frequency core micro-filters.
func isCrossSandboxHook(tag string) bool {
	if tag == "" || tag == "init" || tag == "wp_loaded" || tag == "shutdown" ||
		tag == "plugins_loaded" || tag == "after_setup_theme" || tag == "widgets_init" ||
		tag == "admin_init" || tag == "rest_api_init" || tag == "locale" || tag == "determine_locale" {
		return false
	}
	for _, pfx := range []string{
		"option_", "pre_option_", "default_option_", "site_option_", "transient_",
		"gettext", "ngettext", "sanitize_", "attribute_escape", "esc_",
		"pre_get_posts", "posts_", "query", "map_meta_cap", "user_has_cap",
		"get_post_metadata", "update_postmeta", "added_post_meta", "wp_insert_",
		"rewrite_rules_", "clean_url",
	} {
		if strings.HasPrefix(tag, pfx) {
			return false
		}
	}
	for _, sfx := range []string{"_init", "_loaded", "_setup", "_activation", "_deactivation"} {
		if strings.HasSuffix(tag, sfx) {
			return false
		}
	}
	for _, sub := range []string{"_setup_", "_register_"} {
		if strings.Contains(tag, sub) {
			return false
		}
	}
	return true
}

// StartSandboxManager discovers built per-module .cas bundles, spawns & pre-warms active plugins
// and the active theme concurrently, wires cross-sandbox interop, and attaches to Engine.
func StartSandboxManager(ctx context.Context, eng *lifecycle.Engine, bundleDir, sliceBin string, auditSecrets []string) (*SandboxManager, error) {
	mgr := &SandboxManager{
		engine:         eng,
		bundleDir:      bundleDir,
		sliceBin:       sliceBin,
		auditSec:       auditSecrets,
		activeReqs:     make(map[string]*activeReqEntry),
		instances:      make(map[string]*SliceInstance),
		pools:          make(map[string]*SandboxPool),
		byToken:        make(map[string]*SliceInstance),
		bySlug:         make(map[string]*SliceInstance),
		shortcodeOwner: make(map[string]*SliceInstance),
		restOwner:      make(map[string]*SliceInstance),
		hookByCB:       make(map[string]*SliceInstance),
		hookBatchByCB:  make(map[string]hookBatch),
		hooksByTag:     make(map[string][]hookRoute),
		fnOwner:         make(map[string]*SliceInstance),
		adminMenuOwner:  make(map[string]*SliceInstance),
		adminFilterSkip: make(map[string]bool),
	}

	if resolved, ver := SliceVersion(sliceBin); ver != "" {
		log.Printf("[gopress:sandbox] SliceVM %s (%s)", ver, resolved)
	}
	rpcLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("sandbox manager: listen host rpc: %w", err)
	}
	mgr.hostRPCURL = "http://" + rpcLn.Addr().String() + "/host-rpc"
	mux := http.NewServeMux()
	mux.HandleFunc("/host-rpc", mgr.handleHostRPC)
	mgr.hostSrv = &http.Server{Handler: mux}
	go func() { _ = mgr.hostSrv.Serve(rpcLn) }()

	pluginManifests, themeManifests := DiscoverModules(bundleDir)
	activePlugs := map[string]bool{}
	for _, ap := range eng.ActivePlugins() {
		activePlugs[ap] = true
		base := strings.TrimSuffix(strings.Split(ap, "/")[0], ".php")
		activePlugs[base] = true
	}
	activeThemeSlug, _ := eng.ActiveTheme()
	mgr.activeTheme = activeThemeSlug

	var toStart []*ModuleManifest
	for _, tm := range themeManifests {
		if tm.Slug == activeThemeSlug {
			toStart = append(toStart, tm)
		}
	}
	if len(toStart) == 0 && len(themeManifests) > 0 {
		mgr.activeTheme = themeManifests[0].Slug
		toStart = append(toStart, themeManifests[0])
	}
	for _, pm := range pluginManifests {
		if activePlugs[pm.EntryFile] || activePlugs[pm.Slug] {
			toStart = append(toStart, pm)
		}
	}

	// Canonical WordPress boot order: warm the active theme sandbox FIRST (~250ms) so theme features
	// registered via add_theme_support() (e.g. 'woocommerce', 'post-thumbnails', 'title-tag') are
	// already recorded in Go Core before plugin sandboxes boot and query current_theme_supports().
	var themeStarts, pluginStarts []*ModuleManifest
	for _, m := range toStart {
		if m.Kind == "theme" {
			themeStarts = append(themeStarts, m)
		} else {
			pluginStarts = append(pluginStarts, m)
		}
	}

	var startMu sync.Mutex
	var firstErr error
	bootGroup := func(list []*ModuleManifest) {
		var wg sync.WaitGroup
		for _, m := range list {
			manifest := m
			wg.Add(1)
			go func() {
				defer wg.Done()
				rcfg := ResolveReplicaConfig(manifest)
				inst, err := mgr.spawnAndBoot(ctx, manifest)
				if err != nil {
					startMu.Lock()
					log.Printf("[gopress:sandbox] WARNING: module %s:%s failed to boot: %v", manifest.Kind, manifest.Slug, err)
					if firstErr == nil {
						firstErr = err
					}
					startMu.Unlock()
					return
				}
				pool := mgr.createPool(manifest, rcfg, inst)
				// Pre-warm any configured static replicas (e.g. GOPRESS_SANDBOX_REPLICAS="woocommerce=2") in parallel
				if rcfg.MinReplicas > 1 {
					var repWG sync.WaitGroup
					for r := 1; r < rcfg.MinReplicas; r++ {
						repWG.Add(1)
						go func() {
							defer repWG.Done()
							if rep, rErr := mgr.spawnAndBoot(ctx, manifest); rErr == nil {
								pool.AddReplica(rep)
							} else {
								log.Printf("[gopress:pool] WARNING: replica spawn for %s:%s failed: %v", manifest.Kind, manifest.Slug, rErr)
							}
						}()
					}
					repWG.Wait()
				}
				startMu.Lock()
				mgr.registerInstancePool(inst, pool)
				reps, maxReps := pool.Counts()
				log.Printf("[gopress:sandbox] WARM %s:%s ready in %dms (replicas=%d/%d, cas=%dKB, fns=%d, shortcodes=%v, fuel=%dM, mem=%dMB)",
					manifest.Kind, manifest.Slug, inst.bootMs, reps, maxReps, manifest.CASBytes/1024,
					len(inst.bootManifest.ExportedFunctions), inst.bootManifest.Shortcodes,
					manifest.OCap.FuelLimit/1_000_000, manifest.OCap.MemoryMB)
				for _, be := range inst.bootManifest.BootErrors {
					log.Printf("[gopress:sandbox] BOOT ERROR %s:%s -> %s", manifest.Kind, manifest.Slug, be)
				}
				startMu.Unlock()
			}()
		}
		wg.Wait()
	}
	bootGroup(themeStarts)
	bootGroup(pluginStarts)

	if len(mgr.instances) == 0 && firstErr != nil {
		_ = mgr.Close()
		return nil, firstErr
	}

	mgr.rebuildRoutingAndPrewarm(ctx)
	eng.SetRuntime(mgr)
	if eng.Cron != nil {
		eng.Cron.SetHookRunner(mgr.InvokeCronHook)
	}
	return mgr, nil
}

func (m *SandboxManager) spawnAndBoot(ctx context.Context, man *ModuleManifest) (*SliceInstance, error) {
	t0 := time.Now()
	port, err := findFreePort()
	if err != nil {
		return nil, err
	}
	token := randomHexToken(32)
	inst := &SliceInstance{
		Manifest:   man,
		token:      token,
		sliceURL:   fmt.Sprintf("http://127.0.0.1:%d/rpc", port),
		hostRPCURL: m.hostRPCURL,
		httpClient: newKeepAliveClient(),
		bootedAt:   t0,
	}
	inst.slotCond = sync.NewCond(&inst.slotMu)

	if man.LazyModsPath != "" {
		ls, err := OpenLazyModuleStore(man.LazyModsPath, man.LazyModsSHA256)
		if err != nil {
			return nil, fmt.Errorf("open lazy module archive for %s: %w", man.Slug, err)
		}
		inst.lazyStore = ls
	}

	m.mu.Lock()
	m.byToken[token] = inst
	m.mu.Unlock()

	allowNet := []string{"127.0.0.1"}
	for _, host := range man.OCap.AllowNet {
		if strings.TrimSpace(host) != "" {
			allowNet = append(allowNet, strings.TrimSpace(host))
		}
	}
	workers := 1
	if man.Kind == "theme" {
		// Themes can be re-entered during a single request (theme -> plugin shortcode -> theme filter),
		// so 2 workers prevent deadlock while keeping plugins strictly single-isolate (8x less RAM & zero cold secondary spikes).
		workers = 2
	}
	if rawW := strings.TrimSpace(os.Getenv("GOPRESS_SANDBOX_WORKERS")); rawW != "" {
		if n, err := strconv.Atoi(rawW); err == nil && n >= 1 {
			workers = n
		}
	}
	args := []string{
		"serve", man.CASPath,
		"--port=" + strconv.Itoa(port),
		"--workers=" + strconv.Itoa(workers),
		"--allow-net=" + strings.Join(allowNet, ","),
		"--allow-private-networks",
		"--allow-env=GOPRESS_BRIDGE_ID,GOPRESS_JS_PROFILE,GOPRESS_MEMO_FRAGMENTS",
		"--fuel=" + strconv.FormatUint(man.OCap.FuelLimit, 10),
		"--memory=" + strconv.FormatUint(man.OCap.MemoryMB*1024*1024, 10),
	}
	for _, sec := range m.auditSec {
		if len(sec) >= 8 {
			args = append(args, "--audit-egress="+sec)
			break
		}
	}

	inst.cmd = buildSliceCmd(context.Background(), m.sliceBin, args...)
	inst.cmd.Env = append(os.Environ(), "GOPRESS_BRIDGE_ID="+token, "RUST_MIN_STACK=16777216")
	var stderrBuf bytes.Buffer
	var stderrMu sync.Mutex
	inst.cmd.Stderr = &prefixedWriter{
		prefix: "[slice:" + man.Slug + "] ",
		buf:    &stderrBuf,
		mu:     &stderrMu,
	}
	if os.Getenv("GOPRESS_SLICE_STDOUT") == "1" {
		inst.cmd.Stdout = inst.cmd.Stderr
	}
	if err := inst.cmd.Start(); err != nil {
		m.unmapToken(token)
		inst.close()
		return nil, fmt.Errorf("spawn %s: %w", man.Slug, err)
	}

	bootPayload := map[string]any{
		"op":             "boot",
		"rpc_url":        m.hostRPCURL,
		"site_url":       m.engine.Cfg.SiteURL,
		"home_url":       m.engine.Cfg.HomeURL,
		"options":        m.engine.Options.Snapshot(),
		"options_ver":    m.engine.Options.Version(),
		"theme_supports": m.engine.ThemeSupports(),
	}
	if man.SharedRuntime && man.BundleDescriptor != nil {
		desc := *man.BundleDescriptor
		if len(desc.VFSPaths) == 0 && man.VFSPathsPath != "" {
			if rawVFS, rErr := os.ReadFile(man.VFSPathsPath); rErr == nil {
				var vfs []string
				if json.Unmarshal(rawVFS, &vfs) == nil {
					desc.VFSPaths = vfs
				}
			}
		}
		descCopy := desc
		inst.bootDesc = &descCopy
		bootPayload["bundle_descriptor"] = desc
		if inst.lazyStore != nil {
			// Inline ALL modules for small plugins/themes (<= 512 KB total) so they execute with ZERO
			// load_lazy_module RPCs; for large plugins, inline entrypoints immediately.
			inlineMods := inst.lazyStore.All(512 << 10)
			if inlineMods == nil {
				inlineMods = make(map[string]string, len(desc.PluginEntries)+2)
				for _, pe := range desc.PluginEntries {
					if code, ok := inst.lazyStore.Get(pe.Entry); ok {
						inlineMods[pe.Entry] = code
					}
				}
				if desc.ThemeFunctions != "" {
					if code, ok := inst.lazyStore.Get(desc.ThemeFunctions); ok {
						inlineMods[desc.ThemeFunctions] = code
					}
				}
				if desc.ParentThemeFunctions != "" {
					if code, ok := inst.lazyStore.Get(desc.ParentThemeFunctions); ok {
						inlineMods[desc.ParentThemeFunctions] = code
					}
				}
				// For secondary replicas, pre-inline up to 384 KB of hot modules learned from the primary replica
				// (staying safely under SliceVM's 1 MB HTTP request body limit alongside options + vfs_paths).
				if hotPaths := m.getHotLazyMods(man.Slug); len(hotPaths) > 0 {
					const maxHotBytes = 384 << 10
					used := 0
					for _, hp := range hotPaths {
						if _, exists := inlineMods[hp]; exists {
							continue
						}
						if code, ok := inst.lazyStore.Get(hp); ok && used+len(code) <= maxHotBytes {
							inlineMods[hp] = code
							used += len(code)
						}
					}
				}
			}
			if len(inlineMods) > 0 {
				inst.bootInlineMods = inlineMods
				bootPayload["inline_mods"] = inlineMods
			}
		}
	}

	deadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		var out struct {
			OK       bool         `json:"ok"`
			Manifest BootManifest `json:"manifest"`
			Error    string       `json:"error"`
		}
		err := inst.callDirect(ctx, bootPayload, &out)
		if err == nil && out.OK {
			inst.mu.Lock()
			inst.bootManifest = out.Manifest
			inst.bootMs = time.Since(t0).Milliseconds()
			inst.warmReady = true
			if workers == 1 {
				// Single-worker sandboxes already consumed inline_mods during boot; release Go heap immediately.
				inst.bootInlineMods = nil
			}
			inst.mu.Unlock()
			return inst, nil
		}
		lastErr = err
		if err == nil && out.Error != "" {
			lastErr = fmt.Errorf("worker error: %s", out.Error)
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.unmapToken(token)
	inst.close()
	return nil, fmt.Errorf("boot timeout for %s: %w (stderr: %s)", man.Slug, lastErr, stderrBuf.String())
}

func (m *SandboxManager) unmapToken(tok string) {
	m.mu.Lock()
	delete(m.byToken, tok)
	m.mu.Unlock()
}

func (m *SandboxManager) createPool(man *ModuleManifest, rcfg ReplicaConfig, primary *SliceInstance) *SandboxPool {
	return newSandboxPool(
		man,
		rcfg,
		primary,
		func(ctx context.Context) (*SliceInstance, error) {
			rep, err := m.spawnAndBoot(ctx, man)
			if err != nil {
				return nil, err
			}
			m.warmReplica(ctx, rep)
			return rep, nil
		},
		func(inst *SliceInstance) {
			if inst != nil {
				m.unmapToken(inst.token)
			}
		},
	)
}

func (m *SandboxManager) warmReplica(ctx context.Context, rep *SliceInstance) {
	m.mu.RLock()
	remoteFns := m.allRemoteFns
	remoteClasses := m.allRemoteClasses
	remoteShortcodes := m.allShortcodes
	var oh []string
	for _, tag := range m.allRemoteHooks {
		for _, hr := range m.hooksByTag[tag] {
			if hr.moduleSlug != rep.Manifest.Slug {
				oh = append(oh, tag)
				break
			}
		}
	}
	m.mu.RUnlock()

	rep.mu.Lock()
	rep.otherHooks = oh
	rep.mu.Unlock()

	optsSnap := m.engine.Options.Snapshot()
	optsVer := m.engine.Options.Version()
	curVer := m.routingVer.Load()
	var out map[string]any
	if err := rep.callDirect(ctx, map[string]any{
		"op":                "warm",
		"rpc_url":           m.hostRPCURL,
		"site_url":          m.engine.Cfg.SiteURL,
		"home_url":          m.engine.Cfg.HomeURL,
		"options":           optsSnap,
		"options_ver":       optsVer,
		"routing_ver":       curVer,
		"theme_supports":    m.engine.ThemeSupports(),
		"remote_fns":        remoteFns,
		"remote_classes":    remoteClasses,
		"remote_shortcodes": remoteShortcodes,
		"remote_hooks":      oh,
	}, &out); err == nil {
		rep.lastOptionsVer.Store(optsVer)
		rep.lastRoutingVer.Store(curVer)
	}
}

func (m *SandboxManager) registerInstancePool(inst *SliceInstance, pool *SandboxPool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := inst.Manifest.Kind + ":" + inst.Manifest.Slug
	m.instances[key] = inst
	if pool != nil {
		m.pools[key] = pool
	}
	m.bySlug[inst.Manifest.Slug] = inst
	m.byToken[inst.token] = inst
}

// ReleaseRequest clears per-request replica affinity across all pools once an HTTP request finishes.
func (m *SandboxManager) ReleaseRequest(reqID string) {
	if reqID == "" {
		return
	}
	m.mu.RLock()
	pools := make([]*SandboxPool, 0, len(m.pools))
	for _, p := range m.pools {
		pools = append(pools, p)
	}
	m.mu.RUnlock()
	for _, p := range pools {
		p.ReleaseRequest(reqID)
	}
}

// rebuildRoutingAndPrewarm updates global routing tables, precomputes per-instance otherHooks slices
// (eliminating per-request loops), bumps routingVer, and warms every sandbox in parallel.
func (m *SandboxManager) rebuildRoutingAndPrewarm(ctx context.Context) {
	m.mu.Lock()
	m.shortcodeOwner = make(map[string]*SliceInstance)
	m.restOwner = make(map[string]*SliceInstance)
	m.hookByCB = make(map[string]*SliceInstance)
	m.hookBatchByCB = make(map[string]hookBatch)
	m.hooksByTag = make(map[string][]hookRoute)
	m.fnOwner = make(map[string]*SliceInstance)

	fnSet := map[string]bool{}
	classSet := map[string]bool{}
	hookSet := map[string]bool{}
	scSet := map[string]bool{}
	allInsts := make([]*SliceInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		allInsts = append(allInsts, inst)
	}
	// Canonical WordPress wp-settings.php load order: plugins ALWAYS register hooks before the active theme,
	// so theme callbacks at equal priority (e.g. wp_enqueue_scripts at 10) cascade after plugin defaults.
	sort.Slice(allInsts, func(i, j int) bool {
		iTheme := allInsts[i].Manifest.Kind == "theme"
		jTheme := allInsts[j].Manifest.Kind == "theme"
		if iTheme != jTheme {
			return !iTheme
		}
		return allInsts[i].Manifest.Slug < allInsts[j].Manifest.Slug
	})

	type batchKey struct {
		tag      string
		priority int
	}
	type hookItem struct {
		id           string
		source       string
		acceptedArgs int
	}
	for _, inst := range allInsts {
		bm := inst.bootManifest
		// Group engine hooks by (tag, priority) per sandbox so multiple callbacks in the same
		// plugin/theme at the same priority execute in ONE batched RPC instead of N round-trips!
		grouped := map[batchKey][]hookItem{}
		var groupOrder []batchKey
		for _, h := range bm.Hooks {
			m.hookByCB[h.ID] = inst
			if isCrossSandboxHook(h.Tag) {
				m.hooksByTag[h.Tag] = append(m.hooksByTag[h.Tag], hookRoute{
					moduleSlug: inst.Manifest.Slug,
					callbackID: h.ID,
					priority:   h.Priority,
				})
				hookSet[h.Tag] = true
			}
			if shouldRegisterEngineHook(h.Tag) {
				bk := batchKey{tag: h.Tag, priority: h.Priority}
				if _, exists := grouped[bk]; !exists {
					groupOrder = append(groupOrder, bk)
				}
				grouped[bk] = append(grouped[bk], hookItem{id: h.ID, source: h.Source, acceptedArgs: h.AcceptedArgs})
			}
		}
		prevEnqueuePrio := -999999
		for _, bk := range groupOrder {
			list := grouped[bk]
			// For wp_enqueue_scripts, ALWAYS use invoke_hook_batch with priority bracket (prevPrio, bk.priority]
			// so dynamically registered priority-20 styles (e.g. page builders) are NOT prematurely flushed
			// during a priority-5 or priority-9 registration batch before theme styles (priority 10).
			if len(list) == 1 && bk.tag != "wp_enqueue_scripts" {
				h := list[0]
				m.engine.BaseHooks.AddExternalFilter(bk.tag, h.source, h.id, bk.priority, h.acceptedArgs)
				continue
			}
			ids := make([]string, len(list))
			maxArgs := 1
			for i, h := range list {
				ids[i] = h.id
				if h.acceptedArgs > maxArgs {
					maxArgs = h.acceptedArgs
				}
			}
			batchID := fmt.Sprintf("batch:%s:%s:%d", inst.Manifest.Slug, bk.tag, bk.priority)
			hb := hookBatch{inst: inst, callbackIDs: ids}
			if bk.tag == "wp_enqueue_scripts" {
				hb.dynMinPrio = prevEnqueuePrio + 1
				hb.dynMaxPrio = bk.priority
				hb.hasDynRange = true
				prevEnqueuePrio = bk.priority
			}
			m.hookBatchByCB[batchID] = hb
			m.engine.BaseHooks.AddExternalFilter(bk.tag, list[0].source, batchID, bk.priority, maxArgs)
		}
		// If a sandbox hooks template_redirect/wp, plugins like Elementor & WooCommerce dynamically register
		// wp_enqueue_scripts/wp_head/wp_footer/body_class callbacks at request time during template_redirect.
		// Ensure those lifecycle hooks invoke a lightweight dynamic pass-through batch on this sandbox.
		hasLateSetup := false
		registeredTags := map[string]bool{}
		maxEnqueuePrio := -999999
		for _, bk := range groupOrder {
			registeredTags[bk.tag] = true
			if bk.tag == "wp_enqueue_scripts" && bk.priority > maxEnqueuePrio {
				maxEnqueuePrio = bk.priority
			}
			if bk.tag == "template_redirect" || bk.tag == "wp" {
				hasLateSetup = true
			}
		}
		if hasLateSetup {
			srcLabel := fmt.Sprintf("slicevm:%s:%s", inst.Manifest.Kind, inst.Manifest.Slug)
			for _, dynTag := range []string{"wp_enqueue_scripts", "wp_head", "wp_footer", "body_class"} {
				if dynTag == "wp_enqueue_scripts" {
					// Preserve WordPress stylesheet cascade order for dynamically registered callbacks:
					// priority <= 10 runs at priority 10; priority > 10 (e.g. page-builder priority 20
					// frontend/post CSS) runs at priority 20 AFTER priority-10 theme stylesheets!
					if maxEnqueuePrio < 10 {
						earlyID := fmt.Sprintf("batch:%s:%s:dyn", inst.Manifest.Slug, dynTag)
						m.hookBatchByCB[earlyID] = hookBatch{inst: inst, callbackIDs: nil, dynMinPrio: maxEnqueuePrio + 1, dynMaxPrio: 10, hasDynRange: true}
						m.engine.BaseHooks.AddExternalFilter(dynTag, srcLabel, earlyID, 10, 1)
					}
					if maxEnqueuePrio < 20 {
						minLate := 11
						if maxEnqueuePrio >= 11 {
							minLate = maxEnqueuePrio + 1
						}
						lateID := fmt.Sprintf("batch:%s:%s:dyn_late", inst.Manifest.Slug, dynTag)
						m.hookBatchByCB[lateID] = hookBatch{inst: inst, callbackIDs: nil, dynMinPrio: minLate, dynMaxPrio: 999999, hasDynRange: true}
						m.engine.BaseHooks.AddExternalFilter(dynTag, srcLabel, lateID, 20, 1)
					}
					continue
				}
				if registeredTags[dynTag] {
					continue
				}
				batchID := fmt.Sprintf("batch:%s:%s:dyn", inst.Manifest.Slug, dynTag)
				m.hookBatchByCB[batchID] = hookBatch{inst: inst, callbackIDs: nil}
				m.engine.BaseHooks.AddExternalFilter(dynTag, srcLabel, batchID, 10, 1)
			}
		}
		for _, scTag := range bm.Shortcodes {
			tag := scTag
			m.shortcodeOwner[tag] = inst
			scSet[tag] = true
			m.engine.Shortcodes.Add(tag, func(ctx context.Context, atts map[string]string, inner string, t string) (string, error) {
				return m.InvokeShortcode(ctx, t, atts, inner)
			})
		}
		for _, rr := range bm.RestRoutes {
			cbID := rr.CallbackID
			m.restOwner[cbID] = inst
			if err := m.engine.REST.RegisterRoute(rr.Namespace, rr.Route, rr.Methods, func(ctx context.Context, req *rest.Request) (*rest.Response, error) {
				return m.InvokeREST(ctx, cbID, req)
			}); err != nil {
				log.Printf("[gopress:sandbox] skip invalid REST route %s/%s: %v", rr.Namespace, rr.Route, err)
			}
		}
		if inst.Manifest.Kind == "plugin" {
			for _, fn := range bm.ExportedFunctions {
				if lower := strings.ToLower(fn); lower != "" {
					m.fnOwner[lower] = inst
					fnSet[lower] = true
				}
			}
			for _, cls := range bm.ExportedClasses {
				if lower := strings.ToLower(cls); lower != "" {
					classSet[lower] = true
				}
			}
		}
	}
	for tag := range m.hooksByTag {
		sort.Slice(m.hooksByTag[tag], func(i, j int) bool {
			return m.hooksByTag[tag][i].priority < m.hooksByTag[tag][j].priority
		})
	}
	m.allRemoteFns = sortedKeys(fnSet)
	m.allRemoteClasses = sortedKeys(classSet)
	m.allShortcodes = sortedKeys(scSet)
	m.allRemoteHooks = sortedKeys(hookSet)
	newVer := m.routingVer.Add(1)

	// Precompute immutable per-instance otherHooks once so hot-path RPCs do zero nested loops!
	for _, inst := range allInsts {
		var oh []string
		for _, tag := range m.allRemoteHooks {
			for _, hr := range m.hooksByTag[tag] {
				if hr.moduleSlug != inst.Manifest.Slug {
					oh = append(oh, tag)
					break
				}
			}
		}
		inst.mu.Lock()
		inst.otherHooks = oh
		inst.mu.Unlock()
	}
	remoteFns := m.allRemoteFns
	remoteClasses := m.allRemoteClasses
	remoteShortcodes := m.allShortcodes
	m.mu.Unlock()

	optsSnap := m.engine.Options.Snapshot()
	optsVer := m.engine.Options.Version()

	var wg sync.WaitGroup
	for _, inst := range allInsts {
		inst.mu.RLock()
		oh := inst.otherHooks
		inst.mu.RUnlock()
		reps := []*SliceInstance{inst}
		if inst.pool != nil {
			if pr := inst.pool.Replicas(); len(pr) > 0 {
				reps = pr
			}
		}
		for _, rep := range reps {
			target := rep
			target.mu.Lock()
			target.otherHooks = oh
			target.mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				var out map[string]any
				if err := target.callDirect(ctx, map[string]any{
					"op":                "warm",
					"rpc_url":           m.hostRPCURL,
					"site_url":          m.engine.Cfg.SiteURL,
					"home_url":          m.engine.Cfg.HomeURL,
					"options":           optsSnap,
					"options_ver":       optsVer,
					"routing_ver":       newVer,
					"remote_fns":        remoteFns,
					"remote_classes":    remoteClasses,
					"remote_shortcodes": remoteShortcodes,
					"remote_hooks":      oh,
				}, &out); err == nil {
					target.lastOptionsVer.Store(optsVer)
					target.lastRoutingVer.Store(newVer)
				}
			}()
		}
	}
	wg.Wait()
}

// HotSwapModule spawns & pre-warms a newly packed plugin/theme .cas sandbox, atomically swaps it
// into the live pool with zero downtime, and shuts down the replaced instance.
func (m *SandboxManager) HotSwapModule(ctx context.Context, moduleDir string) (*SandboxTelemetry, error) {
	man, err := LoadModuleManifest(moduleDir)
	if err != nil {
		return nil, err
	}
	newInst, err := m.spawnAndBoot(ctx, man)
	if err != nil {
		return nil, err
	}

	newPool := m.createPool(man, ResolveReplicaConfig(man), newInst)

	key := man.Kind + ":" + man.Slug
	m.mu.Lock()
	oldInst := m.instances[key]
	oldPool := m.pools[key]
	m.instances[key] = newInst
	m.pools[key] = newPool
	m.bySlug[man.Slug] = newInst
	m.byToken[newInst.token] = newInst
	if man.Kind == "theme" {
		m.activeTheme = man.Slug
	}
	m.mu.Unlock()

	m.rebuildRoutingAndPrewarm(ctx)

	if oldPool != nil && oldPool != newPool {
		go oldPool.Close()
	} else if oldInst != nil && oldInst != newInst {
		m.unmapToken(oldInst.token)
		go oldInst.close()
	}

	tel := newInst.telemetry(true)
	return &tel, nil
}

// DeactivateModule cleanly unregisters and shuts down a plugin sandbox without restarting GoPress.
func (m *SandboxManager) DeactivateModule(ctx context.Context, kind, slug string) {
	key := kind + ":" + slug
	m.mu.Lock()
	oldInst := m.instances[key]
	oldPool := m.pools[key]
	delete(m.instances, key)
	delete(m.pools, key)
	delete(m.bySlug, slug)
	if oldInst != nil {
		delete(m.byToken, oldInst.token)
	}
	m.mu.Unlock()

	if oldPool != nil {
		m.rebuildRoutingAndPrewarm(ctx)
		go oldPool.Close()
	} else if oldInst != nil {
		m.rebuildRoutingAndPrewarm(ctx)
		go oldInst.close()
	}
}

// ListSandboxes returns live telemetry for every discovered plugin & theme module (warm + stopped).
func (m *SandboxManager) ListSandboxes() []SandboxTelemetry {
	plugins, themes := DiscoverModules(m.bundleDir)
	all := append(plugins, themes...)

	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]SandboxTelemetry, 0, len(all))
	for _, man := range all {
		key := man.Kind + ":" + man.Slug
		if inst, ok := m.instances[key]; ok {
			out = append(out, inst.telemetry(true))
		} else {
			out = append(out, SandboxTelemetry{
				Slug:      man.Slug,
				Kind:      man.Kind,
				Name:      man.Name,
				Version:   man.Version,
				EntryFile: man.EntryFile,
				Status:    "stopped",
				Active:    false,
				WarmReady: false,
				CASBytes:  man.CASBytes,
				CASSHA256: man.CASSHA256,
				TSFiles:   man.TSFiles,
				OCap:      man.OCap,
			})
		}
	}
	return out
}

// Stats returns aggregate warm-pool telemetry for the dashboard & showcase.
func (m *SandboxManager) Stats() map[string]any {
	sandboxes := m.ListSandboxes()
	warmCount := 0
	var totalCalls, latestUs, latestFuel, totalCASBytes int64
	seenCAS := make(map[string]bool)
	for _, s := range sandboxes {
		casKey := s.CASSHA256
		if casKey == "" {
			casKey = s.Kind + ":" + s.Slug
		}
		if !seenCAS[casKey] {
			seenCAS[casKey] = true
			totalCASBytes += s.CASBytes
		}
		if s.WarmReady {
			warmCount++
			totalCalls += s.TotalCalls
			if s.LastIsolateUs > 0 {
				latestUs = s.LastIsolateUs
				latestFuel = s.LastFuelUsed
			}
		}
	}
	return map[string]any{
		"runtime":         detectedSliceVersionLabel("Per-Module Warm .cas Pool"),
		"mode":            "per-module-warm-pool",
		"warm_sandboxes":  warmCount,
		"total_modules":   len(sandboxes),
		"total_cas_mb":    fmt.Sprintf("%.1f MB", float64(totalCASBytes)/(1024*1024)),
		"last_isolate_us": latestUs,
		"last_fuel_used":  latestFuel,
		"total_rpc_calls": totalCalls,
		"sandboxes":       sandboxes,
	}
}

// Close shuts down every live SliceVM sandbox process and the shared Host RPC server.
func (m *SandboxManager) Close() error {
	m.mu.Lock()
	pools := make([]*SandboxPool, 0, len(m.pools))
	pooled := make(map[*SliceInstance]bool)
	for _, p := range m.pools {
		pools = append(pools, p)
		for _, r := range p.Replicas() {
			pooled[r] = true
		}
	}
	var loose []*SliceInstance
	for _, inst := range m.instances {
		if !pooled[inst] {
			loose = append(loose, inst)
		}
	}
	m.instances = make(map[string]*SliceInstance)
	m.pools = make(map[string]*SandboxPool)
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, p := range pools {
		target := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			target.Close()
		}()
	}
	for _, inst := range loose {
		target := inst
		wg.Add(1)
		go func() {
			defer wg.Done()
			target.close()
		}()
	}
	wg.Wait()

	if m.hostSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.hostSrv.Shutdown(ctx)
	}
	return nil
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
