package lifecycle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/template"
)

func TestFSEBlockThemeTwentyTwentyFiveEndToEnd(t *testing.T) {
	ctx := context.Background()
	refThemeDir := filepath.Join("..", "..", "reference", "wordpress", "wp-content", "themes", "twentytwentyfive")
	if !template.IsBlockTheme(refThemeDir) {
		t.Skip("reference twentytwentyfive block theme not present")
	}

	// 1. Verify theme.json v3 compiler generates @font-face, --wp--preset--*, and layout CSS
	tj, err := template.LoadThemeJSONMerged(refThemeDir, "", "")
	if err != nil {
		t.Fatalf("LoadThemeJSONMerged(twentytwentyfive): %v", err)
	}
	css := tj.GenerateGlobalStylesCSS("http://localhost:8080/wp-content/themes/twentytwentyfive")
	for _, want := range []string{
		"--wp--preset--color--base:",
		"--wp--preset--color--contrast:",
		"--wp--preset--spacing--60:",
		"--wp--style--global--content-size:",
		".is-layout-constrained",
		"@font-face",
		"/wp-content/themes/twentytwentyfive/assets/fonts/",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("expected generated theme.json CSS to contain %q", want)
		}
	}

	// 2. Verify pattern discovery & Go-native pattern evaluation on real twentytwentyfive patterns
	patterns := template.LoadThemePatterns(refThemeDir, "")
	if len(patterns) < 10 {
		t.Fatalf("expected >=10 patterns in twentytwentyfive, got %d", len(patterns))
	}
	qPat, ok := patterns["twentytwentyfive/template-query-loop"]
	if !ok {
		t.Fatalf("missing twentytwentyfive/template-query-loop pattern")
	}
	evaled := template.EvaluatePatternMarkup(qPat.RawBody, "http://localhost:8080/wp-content/themes/twentytwentyfive", "http://localhost:8080")
	if strings.Contains(evaled, "<?php") || !strings.Contains(evaled, "Sorry, but nothing was found.") {
		t.Fatalf("pattern PHP evaluation failed: %s", evaled)
	}

	// 3. Spin up real GoPress Engine configured with twentytwentyfive and test live HTTP rendering
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = wpdb.Close() })
	_ = wpdb.InitSQLiteSchema(ctx)

	cfg := config.FromEnv()
	cfg.MailHost = ""
	cfg.ContentDir = filepath.Join("..", "..", "reference")
	eng, err := NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	_ = eng.Options.Update(ctx, "blogname", "GoPress FSE Site")
	_ = eng.Options.Update(ctx, "blogdescription", "Native Go Block Theme Engine")
	_ = eng.Options.Update(ctx, "stylesheet", "twentytwentyfive")
	_ = eng.Options.Update(ctx, "template", "twentytwentyfive")
	_ = eng.Options.Update(ctx, "permalink_structure", "/%postname%/")
	eng.ReloadSiteState(ctx)

	// Seed author, posts, tag, and approved comment
	uid, _ := wpdb.Insert(ctx, "wp_users", map[string]any{
		"user_login":   "alice",
		"user_pass":    "x",
		"display_name": "Alice Architect",
	})
	postID, err := eng.Repo.InsertPost(ctx, query.Post{
		PostAuthor:    uid,
		PostTitle:     "Hello Block Themes",
		PostName:      "hello-block-themes",
		PostContent:   "<!-- wp:paragraph --><p>Full Site Editing at Go speed!</p><!-- /wp:paragraph -->",
		PostStatus:    "publish",
		PostType:      "post",
		CommentStatus: "open",
	})
	if err != nil {
		t.Fatalf("InsertPost: %v", err)
	}
	_, _ = wpdb.Insert(ctx, "wp_comments", map[string]any{
		"comment_post_ID":  postID,
		"comment_author":   "Bob Reader",
		"comment_content":  "Super crisp block theme rendering!",
		"comment_approved": "1",
		"comment_date":     "2026-12-10 12:00:00",
	})

	// 3a. Render Home (templates/home.html -> header part + hidden-blog-heading + template-query-loop + footer part)
	wHome := httptest.NewRecorder()
	eng.ServeHTTP(wHome, httptest.NewRequest(http.MethodGet, "/", nil))
	if wHome.Code != 200 {
		t.Fatalf("home status=%d", wHome.Code)
	}
	homeBody := wHome.Body.String()
	for _, want := range []string{
		`class="wp-site-blocks"`,
		`id="global-styles-inline-css"`,
		"GoPress FSE Site",
		"Hello Block Themes",
		"Full Site Editing at Go speed!",
		`class="wp-block-post-template`,
	} {
		if !strings.Contains(homeBody, want) {
			t.Fatalf("expected FSE home HTML to contain %q", want)
		}
	}

	// 3b. Render Single Post (templates/single.html -> post-title + written-by + post-content + comments)
	wSingle := httptest.NewRecorder()
	eng.ServeHTTP(wSingle, httptest.NewRequest(http.MethodGet, "/hello-block-themes/", nil))
	if wSingle.Code != 200 {
		t.Fatalf("single status=%d", wSingle.Code)
	}
	singleBody := wSingle.Body.String()
	for _, want := range []string{
		"Hello Block Themes",
		"Alice Architect",
		"Full Site Editing at Go speed!",
		"Bob Reader",
		"Super crisp block theme rendering!",
		"Leave a Reply",
	} {
		if !strings.Contains(singleBody, want) {
			t.Fatalf("expected FSE single HTML to contain %q", want)
		}
	}

	// 3c. Verify wp_template Site Editor DB override takes precedence over filesystem templates/404.html
	_, _ = eng.Repo.InsertPost(ctx, query.Post{
		PostAuthor:  uid,
		PostTitle:   "Custom 404",
		PostName:    "404",
		PostContent: `<!-- wp:group {"layout":{"type":"constrained"}} --><h1>Custom DB 404 Override</h1><!-- /wp:group -->`,
		PostStatus:  "publish",
		PostType:    "wp_template",
	})
	w404 := httptest.NewRecorder()
	eng.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/does-not-exist-fse/", nil))
	if w404.Code != 404 || !strings.Contains(w404.Body.String(), "Custom DB 404 Override") {
		t.Fatalf("expected 404 with wp_template DB override, got status=%d", w404.Code)
	}

	// Verify style variations discovery works cleanly on twentytwentyfive
	vars := template.LoadStyleVariations(refThemeDir)
	if len(vars) == 0 {
		t.Fatalf("expected style variations in twentytwentyfive/styles/")
	}
	_ = os.ErrNotExist
}
