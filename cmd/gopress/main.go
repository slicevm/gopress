package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gopress/gopress/internal/admin"
	"github.com/gopress/gopress/internal/agent"
	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/observability"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/internal/security"
	"github.com/gopress/gopress/internal/showcase"
	"github.com/gopress/gopress/internal/version"
	"github.com/gopress/gopress/transpiler/packer"
	"github.com/gopress/gopress/web"
)

func main() {
	casFlag := flag.String("cas", "", "Path to packed SliceVM .cas bundle (defaults to <bundleDir>/site.cas if present)")
	addrFlag := flag.String("addr", "", "HTTP listen address (overrides GOPRESS_ADDR)")
	verFlag := flag.Bool("version", false, "Print GoPress version and exit")
	flag.Parse()

	if *verFlag {
		fmt.Println(version.String())
		return
	}

	cfg := config.FromEnv()
	if *addrFlag != "" {
		cfg.ListenAddr = *addrFlag
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	wpdb, err := db.Open(cfg.DBDriver, cfg.DBDSN, cfg.TablePrefix)
	if err != nil {
		log.Fatalf("[gopress] database connect (%s): %v", cfg.DBDriver, err)
	}
	defer wpdb.Close()

	if cfg.DBDriver == "sqlite" {
		if err := wpdb.InitSQLiteSchema(ctx); err != nil {
			log.Fatalf("[gopress] init sqlite schema: %v", err)
		}
	}

	engine, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		log.Fatalf("[gopress] engine init: %v", err)
	}

	// Wire Media Service, Admin REST API (/wp-json/gopress/v1/*), 3-Mode AI Agent, and React 19 Admin SPA
	uploadsDir := filepath.Join(cfg.ContentDir, "wordpress", "wp-content", "uploads")
	mediaSvc := media.NewService(engine.Repo, uploadsDir, cfg.SiteURL)
	adminAPI := admin.NewAPI(engine, mediaSvc)
	adminAPI.RegisterREST(engine.REST)
	agentOrch := agent.NewOrchestrator(engine, mediaSvc)
	agentOrch.RegisterREST(engine.REST)
	engine.SetAdminHandler(admin.NewSPAHandler(engine, web.AdminDistFS()))

	// Attach SliceVM runtime: prefer Warm Per-Module .cas SandboxManager, fallback to monolith site.cas
	var sandboxMgr *gpruntime.SandboxManager
	var sliceBridge *gpruntime.SliceBridge
	if *casFlag == "" && gpruntime.HasModularBundles(cfg.BundleDir) {
		if wd, wErr := os.Getwd(); wErr == nil {
			if _, stErr := os.Stat(filepath.Join(wd, "runtime", "worker", "index.ts")); stErr == nil {
				if _, _, _, rtErr := packer.EnsureSharedRuntimeCAS(ctx, wd, cfg.BundleDir, ""); rtErr != nil {
					log.Printf("[gopress] WARNING: shared runtime CAS refresh failed: %v", rtErr)
				}
			}
		}
		log.Printf("[gopress] Starting Warm Per-Module SliceVM Sandbox Pool from %s ...", cfg.BundleDir)
		mgr, err := gpruntime.StartSandboxManager(ctx, engine, cfg.BundleDir, "", cfg.SecretList())
		if err != nil {
			log.Printf("[gopress] WARNING: SandboxManager failed to start (%v) — falling back", err)
		} else {
			sandboxMgr = mgr
			defer sandboxMgr.Close()
			st := sandboxMgr.Stats()
			log.Printf("[gopress] Warm Per-Module Pool online: %v warm sandboxes (%v total .cas)", st["warm_sandboxes"], st["total_cas_mb"])
		}
	}
	if sandboxMgr == nil {
		casPath := *casFlag
		if casPath == "" {
			candidate := filepath.Join(cfg.BundleDir, "site.cas")
			if _, err := os.Stat(candidate); err == nil {
				casPath = candidate
			}
		}
		if casPath != "" {
			log.Printf("[gopress] Starting SliceVM zero-trust sandbox for %s ...", casPath)
			sb, err := gpruntime.StartSliceBridge(ctx, engine, casPath, gpruntime.SlicePolicy{
				FuelLimit:    cfg.SliceFuel,
				MemoryBytes:  cfg.SliceMemory,
				AuditSecrets: cfg.SecretList(),
			})
			if err != nil {
				log.Printf("[gopress] WARNING: SliceVM bridge failed to start (%v) — continuing in Go Core mode", err)
			} else {
				sliceBridge = sb
				defer sliceBridge.Close()
				log.Printf("[gopress] SliceVM sandbox online: %v", sliceBridge.Stats())
			}
		}
	}

	repoRoot, _ := os.Getwd()
	agentOrch.SetSandboxManager(sandboxMgr)
	sandboxCtrl := admin.NewSandboxController(adminAPI, sandboxMgr, repoRoot, cfg.BundleDir)
	sandboxCtrl.RegisterREST(engine.REST)

	if err := engine.Boot(ctx); err != nil {
		log.Fatalf("[gopress] boot lifecycle error: %v", err)
	}
	engine.Cron.Start(ctx, 30*time.Second)

	mux := http.NewServeMux()
	showcase.NewHandler(engine).Register(mux)
	observability.NewHandler(engine, sandboxMgr).Register(mux)
	mux.HandleFunc("/wp-cron.php", engine.Cron.ServeWPCron)
	mux.HandleFunc("/wp-json/gopress/v1/media/upload", adminAPI.ServeMediaUpload)
	mux.HandleFunc("/wp-json/gopress/v1/plugins/upload", sandboxCtrl.ServePluginZipUpload)
	mux.Handle("/", engine.PageCache.Middleware(engine))

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           security.HeadersMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	themeSlug, _ := engine.ActiveTheme()
	baseURL := fmt.Sprintf("http://localhost%s", cfg.ListenAddr)
	if cfg.SiteURL != "" {
		baseURL = cfg.SiteURL
	}
	fmt.Printf("============================================================\n")
	fmt.Printf("  %s\n", version.String())
	fmt.Printf("  GoPress Site:          %s/\n", baseURL)
	fmt.Printf("  Admin SPA:             %s/wp-admin/  (admin / gopress_admin_pass)\n", baseURL)
	fmt.Printf("  Showcase & Inspector:  %s/_gopress/\n", baseURL)
	if cfg.OracleURL != "" {
		fmt.Printf("  Oracle (PHP WP):       %s/\n", cfg.OracleURL)
	} else {
		fmt.Printf("  Oracle (PHP WP):       (not running — use --oracle or `make example-oracle`)\n")
	}
	fmt.Printf("  Active Theme:          %s | Plugins: %d\n", themeSlug, len(engine.ActivePlugins()))
	fmt.Printf("============================================================\n")

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[gopress] listen error: %v", err)
	}
}
