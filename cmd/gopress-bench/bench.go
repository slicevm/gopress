package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type RouteSpec struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Category string `json:"category"`
}

type BenchStats struct {
	OKCount     int     `json:"ok_count"`
	ErrorCount  int     `json:"error_count"`
	WarmupMs    float64 `json:"warmup_ms"`
	P50Ms       float64 `json:"p50_ms"`
	P95Ms       float64 `json:"p95_ms"`
	P99Ms       float64 `json:"p99_ms"`
	AvgMs       float64 `json:"avg_ms"`
	RPS         float64 `json:"rps"`
	CacheHeader string  `json:"cache_header,omitempty"`
	BodyBytes   int     `json:"body_bytes"`
	FirstError  string  `json:"first_error,omitempty"`
}

type RouteComparison struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Category string     `json:"category"`
	GoPress  BenchStats `json:"gopress"`
	Oracle   BenchStats `json:"oracle"`
	Speedup  float64    `json:"speedup"`
}

type SandboxRow struct {
	Slug              string   `json:"slug"`
	Kind              string   `json:"kind"`
	Name              string   `json:"name"`
	Version           string   `json:"version"`
	Status            string   `json:"status"`
	Active            bool     `json:"active"`
	WarmReady         bool     `json:"warm_ready"`
	BootMs            int64    `json:"boot_ms"`
	CASBytes          int64    `json:"cas_bytes"`
	CASSHA256         string   `json:"cas_sha256,omitempty"`
	TSFiles           int      `json:"ts_files"`
	ExportedFunctions int      `json:"exported_functions"`
	Shortcodes        []string `json:"shortcodes"`
	RestNamespaces    []string `json:"rest_namespaces"`
	OCap              struct {
		AllowNet     []string `json:"allow_net"`
		FuelLimit    uint64   `json:"fuel_limit"`
		MemoryMB     uint64   `json:"memory_mb"`
		AllowDBWrite bool     `json:"allow_db_write"`
		AllowMail    bool     `json:"allow_mail"`
	} `json:"ocap"`
}

type GoPressStatus struct {
	ActiveTheme   string          `json:"active_theme"`
	ActivePlugins []string        `json:"active_plugins"`
	DBDriver      string          `json:"db_driver"`
	Security      map[string]any  `json:"security"`
	Sandboxes     []SandboxRow    `json:"sandboxes"`
	WarmSandboxes int             `json:"warm_sandboxes"`
	TotalModules  int             `json:"total_modules"`
}

type TranspilerSummary struct {
	TotalFiles            int            `json:"total_files"`
	CleanFiles            int            `json:"clean_files"`
	FilesWithParseErrors  int            `json:"files_with_parse_errors"`
	TotalEmittedBytes     int64          `json:"total_emitted_bytes"`
	UnsupportedNodeCounts map[string]int `json:"unsupported_node_counts"`
}

func fetchGoPressStatus(ctx context.Context, baseURL string) (*GoPressStatus, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/_gopress/api/status", nil)
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var raw struct {
		ActiveTheme   string         `json:"active_theme"`
		ActivePlugins []string       `json:"active_plugins"`
		DBDriver      string         `json:"db_driver"`
		Security      map[string]any `json:"security"`
		SliceVM       struct {
			WarmSandboxes int          `json:"warm_sandboxes"`
			TotalModules  int          `json:"total_modules"`
			Sandboxes     []SandboxRow `json:"sandboxes"`
		} `json:"slicevm"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	return &GoPressStatus{
		ActiveTheme:   raw.ActiveTheme,
		ActivePlugins: raw.ActivePlugins,
		DBDriver:      raw.DBDriver,
		Security:      raw.Security,
		Sandboxes:     raw.SliceVM.Sandboxes,
		WarmSandboxes: raw.SliceVM.WarmSandboxes,
		TotalModules:  raw.SliceVM.TotalModules,
	}, nil
}

func fetchTranspilerReport(ctx context.Context, baseURL string) TranspilerSummary {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/_gopress/api/report", nil)
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return TranspilerSummary{}
	}
	defer resp.Body.Close()
	var rep TranspilerSummary
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return rep
}

func checkURLAlive(ctx context.Context, rawURL string) bool {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode < 500
}

func benchmarkRoute(ctx context.Context, spec RouteSpec, gpURL, orURL string, oracleAlive bool, gpN, gpC, orN, orC int, uncached bool) RouteComparison {
	gpTarget := strings.TrimRight(gpURL, "/") + spec.Path
	orTarget := strings.TrimRight(orURL, "/") + spec.Path

	gpStats := runHTTPBench(ctx, gpTarget, gpN, gpC, uncached)
	var orStats BenchStats
	if oracleAlive {
		orStats = runHTTPBench(ctx, orTarget, orN, orC, uncached)
	}
	speedup := 0.0
	if orStats.RPS > 0 && gpStats.RPS > 0 {
		speedup = round2(gpStats.RPS / orStats.RPS)
	}
	return RouteComparison{
		Name:     spec.Name,
		Path:     spec.Path,
		Category: spec.Category,
		GoPress:  gpStats,
		Oracle:   orStats,
		Speedup:  speedup,
	}
}

func runHTTPBench(ctx context.Context, baseURL string, n, concurrency int, uncached bool) BenchStats {
	tr := &http.Transport{
		MaxIdleConns:        concurrency * 2,
		MaxIdleConnsPerHost: concurrency * 2,
		DisableCompression:  true,
	}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	defer tr.CloseIdleConnections()

	buildURL := func(seq int) string {
		if !uncached {
			return baseURL
		}
		sep := "?"
		if strings.Contains(baseURL, "?") {
			sep = "&"
		}
		return fmt.Sprintf("%s%snocache=1&bench_seq=%d_%d", baseURL, sep, time.Now().UnixNano(), seq)
	}

	// Warm-up pass (populates L1 cache for cached suite & settles one-time plugin init transients; recorded as warmup_ms)
	w0 := time.Now()
	var warmupMs float64
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildURL(0), nil)
		if err != nil {
			break
		}
		resp, err := client.Do(req)
		if err != nil {
			break
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		cacheHdr := resp.Header.Get("X-GoPress-Cache")
		resp.Body.Close()
		if attempt == 0 {
			warmupMs = round2(float64(time.Since(w0).Microseconds()) / 1000.0)
		}
		if cacheHdr == "HIT" || cacheHdr == "BYPASS" || cacheHdr == "" {
			break
		}
	}

	var mu sync.Mutex
	latencies := make([]float64, 0, n)
	okCount := 0
	errCount := 0
	var firstErr, cacheHdr string
	var bodyBytes int

	jobs := make(chan int, n)
	for i := 1; i <= n; i++ {
		jobs <- i
	}
	close(jobs)

	startAll := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seq := range jobs {
				t0 := time.Now()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildURL(seq), nil)
				if err != nil {
					continue
				}
				resp, err := client.Do(req)
				if err != nil {
					mu.Lock()
					errCount++
					if firstErr == "" {
						firstErr = err.Error()
					}
					mu.Unlock()
					continue
				}
				nBytes, _ := io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				lat := float64(time.Since(t0).Microseconds()) / 1000.0
				mu.Lock()
				if resp.StatusCode < 500 {
					okCount++
					latencies = append(latencies, lat)
					if cacheHdr == "" {
						cacheHdr = resp.Header.Get("X-GoPress-Cache")
					}
					if bodyBytes == 0 {
						bodyBytes = int(nBytes)
					}
				} else {
					errCount++
					if firstErr == "" {
						firstErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
					}
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	totalSec := time.Since(startAll).Seconds()
	if len(latencies) == 0 {
		return BenchStats{ErrorCount: errCount, WarmupMs: warmupMs, FirstError: firstErr}
	}
	sort.Float64s(latencies)
	sum := 0.0
	for _, l := range latencies {
		sum += l
	}
	return BenchStats{
		OKCount:     okCount,
		ErrorCount:  errCount,
		WarmupMs:    warmupMs,
		P50Ms:       round2(percentile(latencies, 0.50)),
		P95Ms:       round2(percentile(latencies, 0.95)),
		P99Ms:       round2(percentile(latencies, 0.99)),
		AvgMs:       round2(sum / float64(len(latencies))),
		RPS:         round2(float64(okCount) / totalSec),
		CacheHeader: cacheHdr,
		BodyBytes:   bodyBytes,
		FirstError:  firstErr,
	}
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(float64(len(sorted))*p)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
