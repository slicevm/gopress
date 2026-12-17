package main

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type MemoryReport struct {
	GoPressCoreRSSMB  float64 `json:"gopress_core_rss_mb"`
	SlicePoolRSSMB    float64 `json:"slice_pool_rss_mb"`
	SliceProcessCount int     `json:"slice_process_count"`
	GoPressTotalRSSMB float64 `json:"gopress_total_rss_mb"`
	TotalCASMB        float64 `json:"total_cas_mb"`
	OracleRSSMB       float64 `json:"oracle_rss_mb"`
	OracleMemRaw      string  `json:"oracle_mem_raw,omitempty"`
	MariaDBMemRaw     string  `json:"mariadb_mem_raw,omitempty"`
	ValkeyMemRaw      string  `json:"valkey_mem_raw,omitempty"`
}

func collectMemoryReport(ctx context.Context, oracleContainer string, status *GoPressStatus) MemoryReport {
	var rep MemoryReport
	var casBytes int64
	seenCAS := make(map[string]bool)
	for _, sb := range status.Sandboxes {
		// Deduplicate shared `gopress-runtime.cas` archives mapped read-only across sandboxes
		if sb.CASSHA256 != "" {
			if seenCAS[sb.CASSHA256] {
				continue
			}
			seenCAS[sb.CASSHA256] = true
		}
		casBytes += sb.CASBytes
	}
	rep.TotalCASMB = round2(float64(casBytes) / (1024 * 1024))

	if runtime.GOOS == "windows" {
		measureWindowsProcesses(ctx, &rep)
	} else {
		measureUnixProcesses(ctx, &rep)
	}
	rep.GoPressTotalRSSMB = round2(rep.GoPressCoreRSSMB + rep.SlicePoolRSSMB)

	if oracleContainer != "" {
		if raw, mb := dockerContainerMem(ctx, oracleContainer); raw != "" {
			rep.OracleMemRaw = raw
			rep.OracleRSSMB = mb
		}
	}
	if raw, _ := dockerContainerMem(ctx, "gopress-db"); raw != "" {
		rep.MariaDBMemRaw = raw
	}
	if raw, _ := dockerContainerMem(ctx, "gopress-valkey"); raw != "" {
		rep.ValkeyMemRaw = raw
	}
	return rep
}

func measureWindowsProcesses(ctx context.Context, rep *MemoryReport) {
	psCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	script := `
$gp = Get-CimInstance Win32_Process -Filter "Name='gopress.exe'" | Select-Object ProcessId, WorkingSetSize
$gpPids = @($gp | ForEach-Object { $_.ProcessId })
$all = Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId, Name, CommandLine, WorkingSetSize
$children = @($all | Where-Object { ($_.Name -eq 'slice.exe') -and (($gpPids -contains $_.ParentProcessId) -or ($_.CommandLine -match 'slice.*serve.*\.cas')) })
$gpMB = ($gp | Measure-Object -Property WorkingSetSize -Sum).Sum / 1MB
$slMB = ($children | Measure-Object -Property WorkingSetSize -Sum).Sum / 1MB
@{ gp_mb = [math]::Round($gpMB, 2); slice_mb = [math]::Round($slMB, 2); slice_cnt = $children.Count } | ConvertTo-Json -Compress
`
	out, err := exec.CommandContext(psCtx, "powershell", "-NoProfile", "-Command", script).Output()
	if err != nil {
		return
	}
	var res struct {
		GpMB     float64 `json:"gp_mb"`
		SliceMB  float64 `json:"slice_mb"`
		SliceCnt int     `json:"slice_cnt"`
	}
	if json.Unmarshal(out, &res) == nil {
		rep.GoPressCoreRSSMB = round2(res.GpMB)
		rep.SlicePoolRSSMB = round2(res.SliceMB)
		rep.SliceProcessCount = res.SliceCnt
	}
}

func measureUnixProcesses(ctx context.Context, rep *MemoryReport) {
	psCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(psCtx, "ps", "-eo", "pid,ppid,rss,args").Output()
	if err != nil {
		return
	}
	var gpKB, sliceKB float64
	sliceCnt := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		rssKB, err := strconv.ParseFloat(fields[2], 64)
		if err != nil {
			continue
		}
		cmd := strings.Join(fields[3:], " ")
		if strings.Contains(cmd, "gopress") && !strings.Contains(cmd, "gopress-bench") && !strings.Contains(cmd, "slice") {
			gpKB += rssKB
		} else if strings.Contains(cmd, "slice") && strings.Contains(cmd, "serve") {
			sliceKB += rssKB
			sliceCnt++
		}
	}
	rep.GoPressCoreRSSMB = round2(gpKB / 1024.0)
	rep.SlicePoolRSSMB = round2(sliceKB / 1024.0)
	rep.SliceProcessCount = sliceCnt
}

func dockerContainerMem(ctx context.Context, name string) (string, float64) {
	dCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(dCtx, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", name).Output()
	if err != nil {
		return "", 0
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return "", 0
	}
	first := strings.TrimSpace(strings.Split(raw, "/")[0])
	return raw, parseDockerMemMB(first)
}

func parseDockerMemMB(s string) float64 {
	s = strings.TrimSpace(s)
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "GiB"):
		mult = 1024.0
		s = strings.TrimSuffix(s, "GiB")
	case strings.HasSuffix(s, "MiB"):
		mult = 1.0
		s = strings.TrimSuffix(s, "MiB")
	case strings.HasSuffix(s, "KiB"):
		mult = 1.0 / 1024.0
		s = strings.TrimSuffix(s, "KiB")
	case strings.HasSuffix(s, "GB"):
		mult = 1000.0
		s = strings.TrimSuffix(s, "GB")
	case strings.HasSuffix(s, "MB"):
		mult = 1.0
		s = strings.TrimSuffix(s, "MB")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return round2(v * mult)
}
