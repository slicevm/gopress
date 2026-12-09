package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDockerMemMB(t *testing.T) {
	cases := map[string]float64{
		"128.5MiB": 128.5,
		"1.5GiB":   1536,
		"512KiB":   0.5,
		"250MB":    250,
	}
	for in, want := range cases {
		if got := parseDockerMemMB(in); got != want {
			t.Errorf("parseDockerMemMB(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestUpdateReadmeBenchBlockIdempotent(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "README.md")
	initial := "# GoPress\n\nIntro.\n\n" + readmeStartMarker + "\nOLD\n" + readmeEndMarker + "\n\nFooter.\n"
	if err := os.WriteFile(tmp, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := &FullBenchmarkReport{
		GeneratedAt:    "2026-12-09T22:00:00Z",
		SecurityPassed: 9,
		SecurityTotal:  9,
		CachedRoutes: []RouteComparison{
			{
				Name:    "Homepage",
				Path:    "/",
				GoPress: BenchStats{RPS: 6500, P50Ms: 0.54},
				Oracle:  BenchStats{RPS: 5.0, P50Ms: 550},
				Speedup: 1300,
			},
		},
	}
	rep.Summary = computeSummary(rep)
	if err := updateReadmeBenchBlock(tmp, rep); err != nil {
		t.Fatal(err)
	}
	gotBytes, _ := os.ReadFile(tmp)
	got := string(gotBytes)
	if !strings.Contains(got, "6500 RPS") || !strings.Contains(got, "1300× faster") || strings.Contains(got, "OLD") {
		t.Fatalf("unexpected README update output:\n%s", got)
	}
	if !strings.Contains(got, "Intro.") || !strings.Contains(got, "Footer.") {
		t.Fatalf("surrounding README content was clobbered:\n%s", got)
	}
}
