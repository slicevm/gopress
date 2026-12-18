package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/version"
)

// gopress-mcp is a lightweight stdio-to-HTTP MCP JSON-RPC 2.0 bridge so external battle-tested
// coding harnesses (OpenCode, Claude Code, Codex CLI, Cursor, Windsurf) can connect directly to
// any live GoPress site's full-scope /wp-json/gopress/v1/mcp server via stdio.
func main() {
	urlFlag := flag.String("url", envOr("GOPRESS_MCP_URL", "http://127.0.0.1:8080/wp-json/gopress/v1/mcp"), "GoPress MCP endpoint URL")
	userFlag := flag.String("user", os.Getenv("GOPRESS_USER"), "WordPress username (for Basic / Application Password auth)")
	passFlag := flag.String("password", envOr("GOPRESS_APP_PASSWORD", os.Getenv("GOPRESS_PASSWORD")), "WordPress Application Password")
	tokenFlag := flag.String("token", os.Getenv("GOPRESS_MCP_TOKEN"), "Optional short-lived GoPress ACP/MCP bearer token")
	sessionFlag := flag.String("session", os.Getenv("GOPRESS_SESSION_ID"), "Optional GoPress agent session ID for staging workspace overlay")
	modesFlag := flag.String("modes", os.Getenv("GOPRESS_MCP_MODES"), "Optional comma-separated modes filter (developer,editor,admin,importer)")
	verFlag := flag.Bool("version", false, "Print gopress-mcp version and exit")
	flag.Parse()
	if *verFlag {
		fmt.Printf("gopress-mcp %s\n", version.Tag())
		return
	}

	endpoint := strings.TrimSpace(*urlFlag)
	if *modesFlag != "" && !strings.Contains(endpoint, "modes=") {
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		endpoint += sep + "modes=" + strings.TrimSpace(*modesFlag)
	}

	client := &http.Client{Timeout: 90 * time.Second}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	out := bufio.NewWriter(os.Stdout)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var reqObj map[string]any
		if err := json.Unmarshal([]byte(line), &reqObj); err != nil {
			continue
		}
		// JSON-RPC notifications (no "id") don't expect a response on stdout
		_, hasID := reqObj["id"]

		httpReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader([]byte(line)))
		if err != nil {
			if hasID {
				writeRPCError(out, reqObj["id"], -32000, err.Error())
			}
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if *tokenFlag != "" {
			httpReq.Header.Set("Authorization", "Bearer "+*tokenFlag)
		} else if *userFlag != "" {
			cred := base64.StdEncoding.EncodeToString([]byte(*userFlag + ":" + *passFlag))
			httpReq.Header.Set("Authorization", "Basic "+cred)
		}
		if *sessionFlag != "" {
			httpReq.Header.Set("X-GoPress-Session", *sessionFlag)
		}

		resp, err := client.Do(httpReq)
		if err != nil {
			if hasID {
				writeRPCError(out, reqObj["id"], -32001, "gopress-mcp upstream error: "+err.Error())
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
		resp.Body.Close()

		if !hasID {
			continue
		}
		if resp.StatusCode >= 400 {
			writeRPCError(out, reqObj["id"], -32002, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))))
			continue
		}
		// Ensure single-line JSON-RPC framing on stdout
		compact := bytes.NewBuffer(nil)
		if json.Compact(compact, body) == nil {
			_, _ = out.Write(compact.Bytes())
		} else {
			_, _ = out.Write(bytes.TrimSpace(body))
		}
		_ = out.WriteByte('\n')
		_ = out.Flush()
	}
}

func writeRPCError(w *bufio.Writer, id any, code int, msg string) {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
	_, _ = w.Write(b)
	_ = w.WriteByte('\n')
	_ = w.Flush()
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
