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
	c := &http.Client{Timeout: 10 * time.Second}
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

func httpGetNoRedirect(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET (no-redirect) %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

func TestComplexPluginsParityAgainstPHPWordPressOracle(t *testing.T) {
	gpURL, orURL := requireLiveStack(t)

	// 1. Redirection plugin (188 PHP files): custom DB tables (wp_redirection_items), spl_autoload_register,
	//    exact 301 & dynamic regex 302 redirects via wp_redirect(), repeatable per-request isolation, and REST namespace.
	redirects := []struct {
		name     string
		path     string
		wantCode int
		wantLoc  string
	}{
		{"exact_301", "/legacy-welcome/", 301, "/2026/12/welcome-to-gopress/"},
		{"regex_302_engineering", "/docs/engineering/", 302, "/category/engineering/"},
		{"regex_302_announcements", "/docs/announcements/", 302, "/category/announcements/"},
		{"repeat_301_isolation", "/legacy-welcome/", 301, "/2026/12/welcome-to-gopress/"},
	}
	for _, tc := range redirects {
		t.Run("redirection_"+tc.name, func(t *testing.T) {
			gpCode, gpHdr, _ := httpGetNoRedirect(t, gpURL+tc.path)
			orCode, orHdr, _ := httpGetNoRedirect(t, orURL+tc.path)
			if gpCode != tc.wantCode || orCode != tc.wantCode {
				t.Fatalf("redirect %s status mismatch: want=%d gopress=%d oracle=%d", tc.path, tc.wantCode, gpCode, orCode)
			}
			if gpHdr.Get("Location") != tc.wantLoc || orHdr.Get("Location") != tc.wantLoc {
				t.Fatalf("redirect %s Location mismatch: want=%q gopress=%q oracle=%q", tc.path, tc.wantLoc, gpHdr.Get("Location"), orHdr.Get("Location"))
			}
			if !strings.EqualFold(gpHdr.Get("X-Redirect-By"), "redirection") || !strings.EqualFold(orHdr.Get("X-Redirect-By"), "redirection") {
				t.Fatalf("redirect %s X-Redirect-By mismatch: gopress=%q oracle=%q", tc.path, gpHdr.Get("X-Redirect-By"), orHdr.Get("X-Redirect-By"))
			}
		})
	}

	t.Run("redirection_rest_namespace", func(t *testing.T) {
		_, _, gpBody := httpGet(t, gpURL+"/wp-json/")
		_, _, orBody := httpGet(t, orURL+"/wp-json/")
		var gpIdx, orIdx struct {
			Namespaces []string `json:"namespaces"`
		}
		if err := json.Unmarshal([]byte(gpBody), &gpIdx); err != nil {
			t.Fatalf("decode GoPress /wp-json/: %v", err)
		}
		if err := json.Unmarshal([]byte(orBody), &orIdx); err != nil {
			t.Fatalf("decode Oracle /wp-json/: %v", err)
		}
		hasNS := func(list []string, target string) bool {
			for _, ns := range list {
				if ns == target {
					return true
				}
			}
			return false
		}
		if !hasNS(gpIdx.Namespaces, "redirection/v1") || !hasNS(orIdx.Namespaces, "redirection/v1") {
			t.Fatalf("expected redirection/v1 REST namespace on both GoPress (%v) and Oracle (%v)", gpIdx.Namespaces, orIdx.Namespaces)
		}
	})

	// 2. The SEO Framework / autodescription (276 PHP files): modern PHP 8+ namespaces, spl_autoload_register,
	//    coroutine yield/send() generators, return-by-reference, foreach-by-ref, and wp_head SEO/OG/Canonical/JSON-LD parity.
	seoChecks := []struct {
		name      string
		path      string
		mustMatch []string
	}{
		{
			name: "single_post_seo",
			path: "/2026/12/welcome-to-gopress/",
			mustMatch: []string{
				"<!-- The SEO Framework by Sybre Waaijer -->",
				`<meta name="robots" content="max-snippet:-1,max-image-preview:large,max-video-preview:-1">`,
				`/2026/12/welcome-to-gopress/">`,
				`<meta name="description" content="GoPress executes WordPress in Go with capability-sandboxed SliceVM isolates and Valkey caching.">`,
				`<meta property="og:type" content="article">`,
				`<meta property="og:site_name" content="GoPress Parity Showcase">`,
				`<meta property="og:title" content="Welcome to GoPress: WordPress Reimagined in Go + SliceVM">`,
				`<meta property="og:description" content="GoPress executes WordPress in Go with capability-sandboxed SliceVM isolates and Valkey caching.">`,
				`<meta name="twitter:card" content="summary_large_image">`,
				`<script type="application/ld+json">`,
				`"@type":"WebSite"`,
				`"@type":"WebPage"`,
			},
		},
		{
			name: "about_page_seo",
			path: "/about/",
			mustMatch: []string{
				"<!-- The SEO Framework by Sybre Waaijer -->",
				`<meta name="robots" content="max-snippet:-1,max-image-preview:large,max-video-preview:-1">`,
				`<meta property="og:type" content="website">`,
				`<meta property="og:title" content="About GoPress">`,
				`<meta name="twitter:title" content="About GoPress">`,
				`<script type="application/ld+json">`,
			},
		},
	}
	for _, tc := range seoChecks {
		t.Run("tsf_"+tc.name, func(t *testing.T) {
			gpCode, _, gpBody := httpGet(t, gpURL+tc.path)
			orCode, _, orBody := httpGet(t, orURL+tc.path)
			if gpCode != 200 || orCode != 200 {
				t.Fatalf("SEO route %s status mismatch: gopress=%d oracle=%d", tc.path, gpCode, orCode)
			}
			for _, sub := range tc.mustMatch {
				if !strings.Contains(gpBody, sub) {
					t.Fatalf("GoPress %s missing SEO tag %q", tc.path, sub)
				}
				if !strings.Contains(orBody, sub) {
					t.Fatalf("Oracle %s missing SEO tag %q", tc.path, sub)
				}
			}
		})
	}
}
