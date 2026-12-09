package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// FullBenchmarkReport is the canonical JSON + Markdown artifact emitted by gopress-bench.
type FullBenchmarkReport struct {
	GeneratedAt      string                `json:"generated_at"`
	Environment      EnvironmentInfo       `json:"environment"`
	CachedRoutes     []RouteComparison     `json:"cached_routes"`
	UncachedRoutes   []RouteComparison     `json:"uncached_routes"`
	Memory           MemoryReport          `json:"memory"`
	Sandboxes        []SandboxRow          `json:"sandboxes"`
	Transpiler       TranspilerSummary     `json:"transpiler"`
	Security         []SecurityCheckResult `json:"security"`
	SecurityPassed   int                   `json:"security_passed"`
	SecurityTotal    int                   `json:"security_total"`
	Summary          ExecutiveSummary      `json:"summary"`
}

type EnvironmentInfo struct {
	OS              string   `json:"os"`
	Arch            string   `json:"arch"`
	NumCPU          int      `json:"num_cpu"`
	GoVersion       string   `json:"go_version"`
	GoPressURL      string   `json:"gopress_url"`
	OracleURL       string   `json:"oracle_url"`
	ActiveTheme     string   `json:"active_theme"`
	ActivePlugins   []string `json:"active_plugins"`
	Samples         int      `json:"samples"`
	Concurrency     int      `json:"concurrency"`
	UncachedSamples int      `json:"uncached_samples"`
}

type ExecutiveSummary struct {
	PeakGoPressRPS      float64 `json:"peak_gopress_rps"`
	AvgCachedSpeedup    float64 `json:"avg_cached_speedup"`
	BestP50Ms           float64 `json:"best_p50_ms"`
	TotalCASMB          float64 `json:"total_cas_mb"`
	WarmSandboxes       int     `json:"warm_sandboxes"`
	CleanPHPFiles       int     `json:"clean_php_files"`
	TotalPHPFiles       int     `json:"total_php_files"`
	SecurityPassRatePct float64 `json:"security_pass_rate_pct"`
}

func main() {
	gpURL := flag.String("gopress", "http://localhost:8080", "Live GoPress server base URL")
	orURL := flag.String("oracle", "http://localhost:8081", "Official PHP WordPress Oracle base URL")
	samples := flag.Int("samples", 100, "Number of warm requests per route against GoPress")
	concurrency := flag.Int("concurrency", 8, "Concurrent workers for warm GoPress benchmark")
	oracleSamples := flag.Int("oracle-samples", 20, "Number of warm requests per route against PHP WordPress Oracle")
	oracleConc := flag.Int("oracle-concurrency", 4, "Concurrent workers for PHP WordPress Oracle")
	uncachedSamples := flag.Int("uncached-samples", 5, "Number of uncached SSR requests per route")
	oracleContainer := flag.String("oracle-container", "gopress-wp-oracle", "Docker container name for PHP WordPress Oracle")
	runSliceVerify := flag.Bool("slice-verify", true, "Run `slice verify-security` 6-vector check")
	jsonOut := flag.String("json", "docs/benchmarks/latest.json", "Path to write structured JSON report")
	reportOut := flag.String("report", "docs/BENCHMARK_REPORT.md", "Path to write full Markdown benchmark report")
	readmePath := flag.String("readme", "README.md", "Path to README.md for auto-updating summary block")
	updateDocs := flag.Bool("update-docs", false, "Write docs/BENCHMARK_REPORT.md, JSON artifact, and update README.md benchmark section")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	fmt.Println("=========================================================================")
	fmt.Println("  GoPress Benchmark, Memory & Zero-Trust Safety Harness")
	fmt.Printf("  GoPress: %s  vs  PHP WordPress Oracle: %s\n", *gpURL, *orURL)
	fmt.Println("=========================================================================")

	status, err := fetchGoPressStatus(ctx, *gpURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[gopress-bench] ERROR: GoPress server not reachable at %s: %v\n", *gpURL, err)
		os.Exit(1)
	}
	repSummary := fetchTranspilerReport(ctx, *gpURL)

	oracleAlive := checkURLAlive(ctx, *orURL+"/wp-json/")
	if !oracleAlive {
		fmt.Printf("[gopress-bench] WARNING: PHP WordPress Oracle not reachable at %s — running GoPress-only measurements.\n", *orURL)
	}

	report := FullBenchmarkReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Environment: EnvironmentInfo{
			OS:              runtime.GOOS,
			Arch:            runtime.GOARCH,
			NumCPU:          runtime.NumCPU(),
			GoVersion:       runtime.Version(),
			GoPressURL:      *gpURL,
			OracleURL:       *orURL,
			ActiveTheme:     status.ActiveTheme,
			ActivePlugins:   status.ActivePlugins,
			Samples:         *samples,
			Concurrency:     *concurrency,
			UncachedSamples: *uncachedSamples,
		},
		Sandboxes:  status.Sandboxes,
		Transpiler: repSummary,
	}

	// 1. Warm Concurrent Throughput Suite
	fmt.Printf("\n[1/4] Running Warm Concurrent Throughput Suite (GoPress c=%d n=%d | Oracle c=%d n=%d)...\n",
		*concurrency, *samples, *oracleConc, *oracleSamples)
	cachedSpecs := []RouteSpec{
		{Name: "Homepage (Full Stack)", Path: "/", Category: "SSR HTML"},
		{Name: "About Page (ACF + TSF SEO)", Path: "/about/", Category: "SSR HTML"},
		{Name: "Contact Page (CF7 Shortcode)", Path: "/contact/", Category: "SSR HTML"},
		{Name: "WooCommerce Shop Catalog", Path: "/shop/", Category: "E-Commerce HTML"},
		{Name: "WP Core REST API (/posts)", Path: "/wp-json/wp/v2/posts", Category: "REST JSON"},
		{Name: "WooCommerce Store API (/products)", Path: "/wp-json/wc/store/v1/products", Category: "E-Commerce JSON"},
	}
	for _, spec := range cachedSpecs {
		cmp := benchmarkRoute(ctx, spec, *gpURL, *orURL, oracleAlive, *samples, *concurrency, *oracleSamples, *oracleConc, false)
		report.CachedRoutes = append(report.CachedRoutes, cmp)
		fmt.Printf("  %-34s | GoPress: %8.1f RPS (p50=%5.2fms, p95=%5.2fms) | Oracle: %6.2f RPS (p50=%6.1fms) | %6.0fx\n",
			spec.Name, cmp.GoPress.RPS, cmp.GoPress.P50Ms, cmp.GoPress.P95Ms, cmp.Oracle.RPS, cmp.Oracle.P50Ms, cmp.Speedup)
	}

	// 2. Uncached / Dynamic SSR & Cart Suite
	fmt.Printf("\n[2/4] Running Uncached / Dynamic SSR Suite (n=%d sequential cache-bypassed)...\n", *uncachedSamples)
	uncachedSpecs := []RouteSpec{
		{Name: "Homepage (Uncached SSR)", Path: "/", Category: "Dynamic SSR"},
		{Name: "WooCommerce Shop (Uncached SSR)", Path: "/shop/", Category: "Dynamic SSR"},
		{Name: "WC Store API Cart (Uncached)", Path: "/wp-json/wc/store/v1/cart", Category: "Dynamic Session API"},
	}
	for _, spec := range uncachedSpecs {
		cmp := benchmarkRoute(ctx, spec, *gpURL, *orURL, oracleAlive, *uncachedSamples, 1, *uncachedSamples, 1, true)
		report.UncachedRoutes = append(report.UncachedRoutes, cmp)
		fmt.Printf("  %-34s | GoPress: p50=%6.1fms avg=%6.1fms (%5.2f RPS) | Oracle: p50=%6.1fms (%5.2f RPS)\n",
			spec.Name, cmp.GoPress.P50Ms, cmp.GoPress.AvgMs, cmp.GoPress.RPS, cmp.Oracle.P50Ms, cmp.Oracle.RPS)
	}

	// 3. Memory & Bundle Footprint Audit
	fmt.Println("\n[3/4] Measuring Process Memory Footprint & Per-Module .cas Sizes...")
	report.Memory = collectMemoryReport(ctx, *oracleContainer, status)
	fmt.Printf("  GoPress Core RSS: %.1f MB | SliceVM Pool (%d sandboxes): %.1f MB | Total GoPress: %.1f MB | Total .cas: %.1f MB\n",
		report.Memory.GoPressCoreRSSMB, report.Memory.SliceProcessCount, report.Memory.SlicePoolRSSMB,
		report.Memory.GoPressTotalRSSMB, report.Memory.TotalCASMB)
	if report.Memory.OracleMemRaw != "" {
		fmt.Printf("  PHP WordPress Oracle (%s): %s (%.1f MB)\n", *oracleContainer, report.Memory.OracleMemRaw, report.Memory.OracleRSSMB)
	}

	// 4. Live Zero-Trust Security & Safety Audit
	fmt.Println("\n[4/4] Running Live Security & Safety Audit (GoPress vs WordPress)...")
	report.Security = runSecurityAudit(ctx, *gpURL, *orURL, oracleAlive, status, *runSliceVerify)
	passed := 0
	for _, sc := range report.Security {
		mark := "PASS"
		if !sc.GoPressPass {
			mark = "FAIL"
		} else {
			passed++
		}
		fmt.Printf("  [%s] %-36s | GoPress: %-28s | WP Oracle: %s\n", mark, sc.Name, sc.GoPressDetail, sc.OracleDetail)
	}
	report.SecurityPassed = passed
	report.SecurityTotal = len(report.Security)

	// Compute Executive Summary
	report.Summary = computeSummary(&report)

	if *updateDocs {
		if *jsonOut != "" {
			if err := os.MkdirAll(filepath.Dir(*jsonOut), 0o755); err == nil {
				raw, _ := json.MarshalIndent(report, "", "  ")
				if err := os.WriteFile(*jsonOut, raw, 0o644); err != nil {
					fmt.Fprintf(os.Stderr, "[gopress-bench] write json failed: %v\n", err)
					os.Exit(1)
				}
				fmt.Printf("\n[gopress-bench] Wrote JSON artifact:    %s\n", *jsonOut)
			}
		}
		if *reportOut != "" {
			if err := os.MkdirAll(filepath.Dir(*reportOut), 0o755); err == nil {
				md := renderFullMarkdownReport(&report)
				if err := os.WriteFile(*reportOut, []byte(md), 0o644); err != nil {
					fmt.Fprintf(os.Stderr, "[gopress-bench] write markdown report failed: %v\n", err)
					os.Exit(1)
				}
				fmt.Printf("[gopress-bench] Wrote Markdown report:  %s\n", *reportOut)
			}
		}
		if *readmePath != "" {
			if err := updateReadmeBenchBlock(*readmePath, &report); err != nil {
				fmt.Fprintf(os.Stderr, "[gopress-bench] update README failed: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("[gopress-bench] Updated README summary: %s\n", *readmePath)
		}
	}

	fmt.Printf("\nDONE! Peak Throughput: %.1f RPS | Best P50: %.2f ms | Avg Speedup: %.0fx | Security: %d/%d PASS\n",
		report.Summary.PeakGoPressRPS, report.Summary.BestP50Ms, report.Summary.AvgCachedSpeedup,
		report.SecurityPassed, report.SecurityTotal)
}
