package parity

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func httpGet(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s failed: %v", url, err)
	}
	return resp.StatusCode, resp.Header, string(body)
}

func requireLiveStack(t *testing.T) (gopressURL, oracleURL string) {
	t.Helper()
	gopressURL = strings.TrimRight(envOr("GOPRESS_URL", "http://localhost:8080"), "/")
	oracleURL = strings.TrimRight(envOr("ORACLE_URL", "http://localhost:8081"), "/")
	c := &http.Client{Timeout: 2 * time.Second}
	if _, err := c.Get(gopressURL + "/_gopress/api/status"); err != nil {
		t.Skipf("GoPress server not running at %s (skipping live parity test): %v", gopressURL, err)
	}
	if _, err := c.Get(oracleURL + "/wp-json/"); err != nil {
		t.Skipf("PHP WordPress Oracle not running at %s (skipping live parity test): %v", oracleURL, err)
	}
	return gopressURL, oracleURL
}

func TestRESTParityAgainstPHPWordPressOracle(t *testing.T) {
	gpURL, orURL := requireLiveStack(t)

	// 1. /wp-json/wp/v2/posts exact ID & slug parity
	gpCode, _, gpBody := httpGet(t, gpURL+"/wp-json/wp/v2/posts")
	orCode, _, orBody := httpGet(t, orURL+"/wp-json/wp/v2/posts")
	if gpCode != 200 || orCode != 200 {
		t.Fatalf("status mismatch: gopress=%d oracle=%d", gpCode, orCode)
	}

	var gpPosts, orPosts []map[string]any
	if err := json.Unmarshal([]byte(gpBody), &gpPosts); err != nil {
		t.Fatalf("decode gopress posts: %v", err)
	}
	if err := json.Unmarshal([]byte(orBody), &orPosts); err != nil {
		t.Fatalf("decode oracle posts: %v", err)
	}
	if len(gpPosts) != len(orPosts) {
		t.Fatalf("post count mismatch: gopress=%d oracle=%d", len(gpPosts), len(orPosts))
	}
	for i := range orPosts {
		if gpPosts[i]["id"] != orPosts[i]["id"] || gpPosts[i]["slug"] != orPosts[i]["slug"] {
			t.Fatalf("post[%d] mismatch:\ngopress: id=%v slug=%v\noracle:  id=%v slug=%v",
				i, gpPosts[i]["id"], gpPosts[i]["slug"], orPosts[i]["id"], orPosts[i]["slug"])
		}
	}

	// 2. /wp-json/wp/v2/pages parity
	gpCode, _, gpBody = httpGet(t, gpURL+"/wp-json/wp/v2/pages")
	orCode, _, orBody = httpGet(t, orURL+"/wp-json/wp/v2/pages")
	if gpCode != 200 || orCode != 200 {
		t.Fatalf("pages status mismatch: gopress=%d oracle=%d", gpCode, orCode)
	}
	var gpPages, orPages []map[string]any
	_ = json.Unmarshal([]byte(gpBody), &gpPages)
	_ = json.Unmarshal([]byte(orBody), &orPages)
	if len(gpPages) != len(orPages) {
		t.Fatalf("pages count mismatch: gopress=%d oracle=%d", len(gpPages), len(orPages))
	}

	// 3. /wp-json/wp/v2/categories parity
	gpCode, _, gpBody = httpGet(t, gpURL+"/wp-json/wp/v2/categories")
	orCode, _, orBody = httpGet(t, orURL+"/wp-json/wp/v2/categories")
	if gpCode != 200 || orCode != 200 {
		t.Fatalf("categories status mismatch: gopress=%d oracle=%d", gpCode, orCode)
	}
	var gpCats, orCats []map[string]any
	_ = json.Unmarshal([]byte(gpBody), &gpCats)
	_ = json.Unmarshal([]byte(orBody), &orCats)
	if len(gpCats) != len(orCats) {
		t.Fatalf("categories count mismatch: gopress=%d oracle=%d", len(gpCats), len(orCats))
	}
}

func TestFrontendRoutesAndSecurityParity(t *testing.T) {
	gpURL, orURL := requireLiveStack(t)

	routes := []struct {
		path      string
		wantCode  int
		mustMatch []string
	}{
		{"/", 200, []string{"GoPress Parity Showcase", "twentytwentyone/style.css", "is-light-theme", "Welcome to GoPress"}},
		{"/2026/12/welcome-to-gopress/", 200, []string{"twentytwentyone/style.css", "Running real WordPress themes and plugins on Go", "Powered by ACF Free", "Akismet Anti-Spam"}},
		{"/about/", 200, []string{"About GoPress", "twentytwentyone/style.css"}},
		{"/contact/", 200, []string{"Contact Us", "wpcf7-form", `name="your-name"`, `name="your-email"`, `name="your-message"`, `value="Send Message"`, "akismet-fields-container"}},
		{"/category/engineering/", 200, []string{"Transpiling Real PHP ASTs"}},
		{"/feed/", 200, []string{"<rss", "GoPress Parity Showcase"}},
		{"/this-route-does-not-exist-999/", 404, nil},
	}

	for _, tc := range routes {
		t.Run(tc.path, func(t *testing.T) {
			gpCode, _, gpBody := httpGet(t, gpURL+tc.path)
			orCode, _, _ := httpGet(t, orURL+tc.path)
			if gpCode != tc.wantCode || orCode != tc.wantCode {
				t.Fatalf("path %s status mismatch: want=%d gopress=%d oracle=%d", tc.path, tc.wantCode, gpCode, orCode)
			}
			for _, substr := range tc.mustMatch {
				if !strings.Contains(gpBody, substr) {
					t.Fatalf("path %s missing %q in GoPress output (len=%d)", tc.path, substr, len(gpBody))
				}
			}
		})
	}

	// Security assertion: GoPress must NEVER serve raw .php source files
	secCode, _, _ := httpGet(t, gpURL+"/wp-content/plugins/hello.php")
	if secCode != http.StatusForbidden {
		t.Fatalf("expected 403 for static .php file request, got %d", secCode)
	}
}
