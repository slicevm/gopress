package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gopress/gopress/internal/sitetemplates"
	"github.com/gopress/gopress/transpiler/packer"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	repoRoot, err := filepath.Abs(".")
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	sub := strings.ToLower(os.Args[1])

	switch sub {
	case "list":
		fmt.Println("Registered GoPress Website Templates (Dev & Side-by-Side PHP WP Comparison):")
		fmt.Println(strings.Repeat("=", 86))
		for _, s := range sitetemplates.All() {
			fmt.Printf("  %-12s  GoPress :%-4d | PHP WP Oracle :%-4d | %s\n", s.ID, s.GoPressPort, s.OraclePort, s.Name)
			fmt.Printf("                %s\n", s.Description)
		}
		fmt.Println("\nQuick Commands:")
		fmt.Println("  gopress-site up <id> --oracle     Fetch, migrate, transpile, boot PHP 8.4 Oracle + GoPress")
		fmt.Println("  gopress-site compare <id>         Run live HTTP/HTML/CSS parity check vs PHP 8.4 Oracle")
		fmt.Println("  gopress-site down <id>            Stop & remove the template's PHP 8.4 Oracle container")

	case "stage", "up":
		if len(os.Args) < 3 {
			log.Fatalf("usage: gopress-site %s <template-id> [--oracle] [--retranspile] [--no-serve]", sub)
		}
		id := os.Args[2]
		fs := flag.NewFlagSet(sub, flag.ExitOnError)
		withOracle := fs.Bool("oracle", false, "Also boot Stock PHP 8.4 WordPress Oracle Docker container for side-by-side comparison")
		retranspile := fs.Bool("retranspile", false, "Force re-transpilation even if .cas bundles already exist")
		noServe := fs.Bool("no-serve", sub == "stage", "Prepare site & Oracle without blocking in foreground GoPress server")
		_ = fs.Parse(os.Args[3:])

		spec, ok := sitetemplates.Get(id)
		if !ok {
			log.Fatalf("unknown template %q (run `gopress-site list`)", id)
		}
		paths := sitetemplates.SitePaths(repoRoot, spec.ID)

		fmt.Printf("=== [1/4] Fetching upstream GitHub repos for %q (%s) ===\n", spec.ID, spec.Name)
		if err := sitetemplates.Fetch(ctx, spec, repoRoot); err != nil {
			log.Fatal(err)
		}

		fmt.Printf("=== [2/4] Staging & migrating via gopress-migrate -> %s ===\n", paths.SiteDir)
		migRep, err := sitetemplates.StageAndMigrate(ctx, spec, repoRoot)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("    Migrated %d files (%d uploads), %d SQL stmts, %d URL rewrites in %dms\n",
			migRep.FilesExtracted, migRep.MediaFiles, migRep.SQLStatements, migRep.URLRewrites, migRep.DurationMs)

		needTranspile := *retranspile
		if _, err := os.Stat(filepath.Join(paths.BundlesDir, "report.json")); err != nil {
			needTranspile = true
		}
		if needTranspile {
			fmt.Printf("=== [3/4] Transpiling & packing isolated SliceVM .cas bundles -> %s ===\n", paths.BundlesDir)
			tr, err := sitetemplates.Transpile(ctx, spec, repoRoot)
			if err != nil {
				log.Fatal(err)
			}
			fmt.Printf("    Transpiled %d/%d clean PHP files (%d parse errs) in %dms:\n",
				tr.CleanFiles, tr.TotalFiles, tr.ParseErrs, tr.DurationMs)
			for _, m := range tr.Modules {
				fmt.Printf("      - %s\n", m)
			}
		} else {
			fmt.Printf("=== [3/4] Reusing existing .cas bundles in %s (pass --retranspile to rebuild) ===\n", paths.BundlesDir)
			// Always keep the shared gopress-runtime.cas synchronized with runtime/**/*.ts (fast SHA-256 no-op when fresh)
			if _, _, _, rtErr := packer.EnsureSharedRuntimeCAS(ctx, repoRoot, paths.BundlesDir, ""); rtErr != nil {
				log.Printf("[gopress-site] warning: refresh shared runtime CAS: %v", rtErr)
			}
		}

		if *withOracle {
			fmt.Printf("=== [4/4] Booting Stock PHP 8.4 WordPress Oracle (%s -> %s) ===\n", spec.OracleContainerName(), spec.OracleURL())
			if err := sitetemplates.BootOracleDocker(ctx, spec, repoRoot); err != nil {
				log.Fatal(err)
			}
			fmt.Printf("    PHP 8.4 WordPress Oracle Ready: %s\n", spec.OracleURL())
		}

		if *noServe {
			fmt.Printf("\nTemplate %q ready! Boot GoPress anytime with:\n  gopress-site up %s\n", spec.ID, spec.ID)
			return
		}

		gpBin := filepath.Join(repoRoot, "bin", "gopress")
		if runtime.GOOS == "windows" {
			gpBin += ".exe"
		}
		if _, err := os.Stat(gpBin); err != nil {
			fmt.Printf("Building %s...\n", gpBin)
			bCmd := exec.CommandContext(ctx, "go", "build", "-o", gpBin, "./cmd/gopress")
			bCmd.Stdout = os.Stdout
			bCmd.Stderr = os.Stderr
			if err := bCmd.Run(); err != nil {
				log.Fatalf("build gopress: %v", err)
			}
		}

		fmt.Printf("\n====================================================================\n")
		fmt.Printf("  Template:         %s (%s)\n", spec.Name, spec.ID)
		fmt.Printf("  GoPress Live:     %s/\n", spec.GoPressURL())
		fmt.Printf("  GoPress Admin:    %s/wp-admin/  (admin / gopress_admin_pass)\n", spec.GoPressURL())
		fmt.Printf("  GoPress X-Ray:    %s/_gopress/\n", spec.GoPressURL())
		if *withOracle {
			fmt.Printf("  PHP 8.4 Oracle:   %s/\n", spec.OracleURL())
		}
		fmt.Printf("====================================================================\n\n")

		oracleEnvURL := ""
		if *withOracle {
			oracleEnvURL = spec.OracleURL()
		}
		srv := exec.CommandContext(ctx, gpBin)
		srv.Stdout = os.Stdout
		srv.Stderr = os.Stderr
		srv.Env = append(os.Environ(),
			fmt.Sprintf("GOPRESS_ADDR=:%d", spec.GoPressPort),
			"GOPRESS_SITE_URL="+spec.GoPressURL(),
			"GOPRESS_HOME_URL="+spec.GoPressURL(),
			"GOPRESS_ORACLE_URL="+oracleEnvURL,
			"GOPRESS_DB_DRIVER=sqlite",
			"GOPRESS_DB_DSN="+paths.SQLitePath,
			"GOPRESS_CONTENT_DIR="+paths.WPContentDir,
			"GOPRESS_BUNDLE_DIR="+paths.BundlesDir,
			"GOPRESS_CACHE_URL=",
			"GOPRESS_PAGE_CACHE_TTL=0",
			"GOPRESS_MAIL_HOST=",
		)
		if err := srv.Run(); err != nil {
			log.Fatal(err)
		}

	case "compare":
		if len(os.Args) < 3 {
			log.Fatal("usage: gopress-site compare <template-id>")
		}
		spec, ok := sitetemplates.Get(os.Args[2])
		if !ok {
			log.Fatalf("unknown template %q", os.Args[2])
		}
		fmt.Printf("Side-by-Side Parity Check: %s\n", spec.Name)
		fmt.Printf("GoPress: %s   vs   PHP 8.4 WordPress Oracle: %s\n", spec.GoPressURL(), spec.OracleURL())
		fmt.Println(strings.Repeat("-", 104))
		fmt.Printf("%-34s | %-18s | %-18s | %-12s | %s\n", "Route", "GoPress", "PHP 8.4 WP", "Stylesheets", "Checks")
		fmt.Println(strings.Repeat("-", 104))
		results := sitetemplates.Compare(ctx, spec)
		failed := 0
		for _, r := range results {
			gpCol := fmt.Sprintf("HTTP %d (%5.1fms)", r.GPStatus, r.GPMs)
			orCol := fmt.Sprintf("HTTP %d (%5.1fms)", r.OracleStatus, r.OracleMs)
			if r.OracleStatus == 0 {
				orCol = "offline"
			}
			stCol := fmt.Sprintf("GP:%d / WP:%d", r.GPStyles, r.OracleStyles)
			verdict := "PASS"
			if !r.StatusMatch || r.OldURLLeak || len(r.MissingTokens) > 0 {
				failed++
				verdict = fmt.Sprintf("DIFF missing=%v leak=%v", r.MissingTokens, r.OldURLLeak)
			}
			fmt.Printf("%-34s | %-18s | %-18s | %-12s | %s\n", r.Path, gpCol, orCol, stCol, verdict)
		}
		fmt.Println(strings.Repeat("-", 104))
		if failed > 0 {
			os.Exit(1)
		}

	case "down":
		if len(os.Args) < 3 {
			log.Fatal("usage: gopress-site down <template-id>")
		}
		spec, ok := sitetemplates.Get(os.Args[2])
		if !ok {
			log.Fatalf("unknown template %q", os.Args[2])
		}
		if err := sitetemplates.DownOracleDocker(ctx, spec); err != nil {
			fmt.Printf("Container %s not running or already removed.\n", spec.OracleContainerName())
		} else {
			fmt.Printf("Stopped & removed %s.\n", spec.OracleContainerName())
		}

	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("Usage: gopress-site <list|stage|up|compare|down> [template-id] [flags]")
}
