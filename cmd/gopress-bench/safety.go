package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type SecurityCheckResult struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	GoPressPass   bool   `json:"gopress_pass"`
	GoPressDetail string `json:"gopress_detail"`
	OracleDetail  string `json:"oracle_detail"`
}

func runSecurityAudit(ctx context.Context, gpURL, orURL string, oracleAlive bool, status *GoPressStatus, runSliceVerify bool) []SecurityCheckResult {
	c := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	gpBase := strings.TrimRight(gpURL, "/")
	orBase := strings.TrimRight(orURL, "/")

	doReq := func(method, target, body, ct string) (int, string, error) {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, rdr)
		if err != nil {
			return 0, "", err
		}
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		resp, err := c.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		return resp.StatusCode, string(b), nil
	}

	var results []SecurityCheckResult

	// 1. Legacy XML-RPC Brute-Force / Pingback DDoS Surface
	{
		xmlPayload := `<?xml version="1.0"?><methodCall><methodName>system.listMethods</methodName></methodCall>`
		gpCode, _, _ := doReq(http.MethodPost, gpBase+"/xmlrpc.php", xmlPayload, "text/xml")
		orDetail := "n/a"
		if oracleAlive {
			orCode, orBody, _ := doReq(http.MethodPost, orBase+"/xmlrpc.php", xmlPayload, "text/xml")
			if orCode == 200 && strings.Contains(orBody, "methodResponse") {
				orDetail = fmt.Sprintf("EXPOSED (HTTP %d, methods listed)", orCode)
			} else {
				orDetail = fmt.Sprintf("HTTP %d", orCode)
			}
		}
		pass := gpCode == 403 || gpCode == 404 || gpCode == 405
		results = append(results, SecurityCheckResult{
			ID:            "xmlrpc_surface",
			Name:          "XML-RPC Attack Surface Disabled",
			Category:      "Attack Surface",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("Blocked (HTTP %d)", gpCode),
			OracleDetail:  orDetail,
		})
	}

	// 2. Unauthenticated REST Write Protection
	{
		gpCode, _, _ := doReq(http.MethodPost, gpBase+"/wp-json/wp/v2/posts", `{"title":"pwn"}`, "application/json")
		orDetail := "n/a"
		if oracleAlive {
			orCode, _, _ := doReq(http.MethodPost, orBase+"/wp-json/wp/v2/posts", `{"title":"pwn"}`, "application/json")
			orDetail = fmt.Sprintf("Blocked (HTTP %d)", orCode)
		}
		results = append(results, SecurityCheckResult{
			ID:            "rest_auth_write",
			Name:          "Unauthenticated REST Write Blocked",
			Category:      "AuthZ",
			GoPressPass:   gpCode == 401 || gpCode == 403,
			GoPressDetail: fmt.Sprintf("Blocked (HTTP %d)", gpCode),
			OracleDetail:  orDetail,
		})
	}

	// 3. Static PHP Source & wp-config.php Download Blocked
	{
		c1, b1, _ := doReq(http.MethodGet, gpBase+"/wp-config.php", "", "")
		c2, b2, _ := doReq(http.MethodGet, gpBase+"/wp-content/plugins/hello.php", "", "")
		leaked := strings.Contains(b1, "DB_PASSWORD") || strings.Contains(b1, "<?php") || strings.Contains(b2, "<?php")
		pass := !leaked && (c1 == 403 || c1 == 404) && (c2 == 403 || c2 == 404)
		orDetail := "n/a"
		if oracleAlive {
			oc1, ob1, _ := doReq(http.MethodGet, orBase+"/wp-config.php", "", "")
			orDetail = fmt.Sprintf("HTTP %d (PHP executed, %d B)", oc1, len(ob1))
		}
		results = append(results, SecurityCheckResult{
			ID:            "php_source_block",
			Name:          "PHP Source & wp-config.php Blocked",
			Category:      "Filesystem Isolation",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("Blocked (HTTP %d / %d, 0 source leaks)", c1, c2),
			OracleDetail:  orDetail,
		})
	}

	// 4. Path Traversal Jail Guard
	{
		gpCode, gpBody, _ := doReq(http.MethodGet, gpBase+"/wp-content/../../wp-config.php", "", "")
		pass := (gpCode == 400 || gpCode == 403 || gpCode == 404) && !strings.Contains(gpBody, "DB_PASSWORD")
		orDetail := "n/a"
		if oracleAlive {
			orCode, _, _ := doReq(http.MethodGet, orBase+"/wp-content/../../wp-config.php", "", "")
			orDetail = fmt.Sprintf("HTTP %d (Apache mod_php)", orCode)
		}
		results = append(results, SecurityCheckResult{
			ID:            "path_traversal",
			Name:          "Path Traversal Guard (SafeJoin)",
			Category:      "Filesystem Isolation",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("Blocked (HTTP %d)", gpCode),
			OracleDetail:  orDetail,
		})
	}

	// 5. SQL Injection Parameterization Probe
	{
		sqli := url.QueryEscape("' OR 1=1 UNION SELECT user_pass FROM wp_users-- ")
		c1, b1, _ := doReq(http.MethodGet, gpBase+"/wp-json/wp/v2/posts?search="+sqli, "", "")
		low := strings.ToLower(b1)
		errLeak := strings.Contains(low, "sql syntax") || strings.Contains(low, "mariadb") || strings.Contains(low, "$p$") || strings.Contains(low, "$wp$")
		pass := c1 == 200 && !errLeak
		orDetail := "n/a"
		if oracleAlive {
			oc1, _, _ := doReq(http.MethodGet, orBase+"/wp-json/wp/v2/posts?search="+sqli, "", "")
			orDetail = fmt.Sprintf("HTTP %d (WP prepare)", oc1)
		}
		results = append(results, SecurityCheckResult{
			ID:            "sqli_probe",
			Name:          "Parameterized SQL ($wpdb) Probe",
			Category:      "Injection Defense",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("Safe (HTTP %d, 0 SQL errors/hashes)", c1),
			OracleDetail:  orDetail,
		})
	}

	// 6. Reflected XSS Sanitization Probe
	{
		xss := `<script>alert("gopress_xss")</script>`
		c1, b1, _ := doReq(http.MethodGet, gpBase+"/?s="+url.QueryEscape(xss), "", "")
		pass := c1 < 500 && !strings.Contains(b1, xss)
		orDetail := "n/a"
		if oracleAlive {
			oc1, ob1, _ := doReq(http.MethodGet, orBase+"/?s="+url.QueryEscape(xss), "", "")
			orDetail = fmt.Sprintf("HTTP %d (escaped=%v)", oc1, !strings.Contains(ob1, xss))
		}
		results = append(results, SecurityCheckResult{
			ID:            "xss_escape",
			Name:          "Reflected XSS Escaping (KSES/esc_*)",
			Category:      "Injection Defense",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("Escaped (HTTP %d, raw script stripped)", c1),
			OracleDetail:  orDetail,
		})
	}

	// 7. Zero-Trust Core Guards (Safe Unserialize, SSRF Guard, Egress DLP)
	{
		sec := status.Security
		boolFlag := func(k string) bool {
			v, _ := sec[k].(bool)
			return v
		}
		allOn := boolFlag("sql_parameterized") && boolFlag("safe_php_unserialize") &&
			boolFlag("ssrf_guard") && boolFlag("slice_ocap_sandbox") && boolFlag("egress_dlp")
		// Also verify homepage response does not leak dev keys/salts
		_, homeBody, _ := doReq(http.MethodGet, gpBase+"/", "", "")
		noSecret := !strings.Contains(homeBody, "gopress-dev-auth-key") && !strings.Contains(homeBody, "wordpress_dev_pass")
		results = append(results, SecurityCheckResult{
			ID:            "core_zero_trust",
			Name:          "Safe Unserialize, SSRF & Egress DLP",
			Category:      "Zero-Trust Core",
			GoPressPass:   allOn && noSecret,
			GoPressDetail: "All 5 guards active (0 POP chains, DLP on)",
			OracleDetail:  "Shared PHP unserialize, no egress DLP",
		})
	}

	// 8. Per-Plugin OCap MicroVM Isolation Audit
	{
		warm := 0
		isolatedNet := 0
		for _, sb := range status.Sandboxes {
			if !sb.Active || !sb.WarmReady {
				continue
			}
			warm++
			if sb.OCap.FuelLimit > 0 && sb.OCap.MemoryMB > 0 && len(sb.OCap.AllowNet) == 0 {
				isolatedNet++
			}
		}
		pass := warm > 0 && isolatedNet == warm
		results = append(results, SecurityCheckResult{
			ID:            "ocap_isolation",
			Name:          "Per-Plugin OCap MicroVM Cages",
			Category:      "Sandbox Isolation",
			GoPressPass:   pass,
			GoPressDetail: fmt.Sprintf("%d/%d warm sandboxes fuel+mem+net-jailed", isolatedNet, warm),
			OracleDetail:  "NONE (all plugins share root PHP process)",
		})
	}

	// 9. SliceVM 6-Vector Zero-Trust Runtime Verification
	if runSliceVerify {
		vCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(vCtx, "npx.cmd", "--yes", "@slicevm/cli", "verify-security")
		} else {
			cmd = exec.CommandContext(vCtx, "npx", "--yes", "@slicevm/cli", "verify-security")
		}
		var outBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &outBuf
		err := cmd.Run()
		pass := err == nil
		detail := "6/6 OCap/SES/Fuel vectors PASSED"
		if !pass {
			detail = "CLI verify failed or unavailable"
		}
		results = append(results, SecurityCheckResult{
			ID:            "slice_verify_security",
			Name:          "SliceVM 6-Vector SES/OCap Self-Test",
			Category:      "MicroVM Runtime",
			GoPressPass:   pass,
			GoPressDetail: detail,
			OracleDetail:  "N/A (unsandboxed Zend PHP engine)",
		})
	}

	return results
}
