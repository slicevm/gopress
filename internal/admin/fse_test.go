package admin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gopress/gopress/internal/media"
	"github.com/gopress/gopress/internal/rest"
)

func TestFSESiteEditorStateSaveResetGlobalStylesAndPreview(t *testing.T) {
	eng, _, _, u := setupAdminTest(t)
	ctx := context.Background()

	// Create a temporary block theme inside eng.Cfg.ContentDir/themes/test-fse
	tmpContent := t.TempDir()
	eng.Cfg.ContentDir = tmpContent
	themeDir := filepath.Join(tmpContent, "themes", "test-fse")
	if err := os.MkdirAll(filepath.Join(themeDir, "templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(themeDir, "parts"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(themeDir, "theme.json"), []byte(`{
		"version": 3,
		"settings": { "color": { "palette": [{"slug":"primary","color":"#1d4ed8","name":"Primary"}] } },
		"styles": { "color": { "background": "#fafaf9", "text": "#111827" } }
	}`), 0o644)
	_ = os.WriteFile(filepath.Join(themeDir, "templates", "index.html"), []byte(`<!-- wp:template-part {"slug":"header"} /-->
<!-- wp:heading {"level":1} --><h1>Theme Index</h1><!-- /wp:heading -->`), 0o644)
	_ = os.WriteFile(filepath.Join(themeDir, "parts", "header.html"), []byte(`<!-- wp:paragraph --><p>Theme Header</p><!-- /wp:paragraph -->`), 0o644)

	_ = eng.Options.Update(ctx, "stylesheet", "test-fse")
	_ = eng.Options.Update(ctx, "template", "test-fse")
	eng.ReloadSiteState(ctx)

	mediaSvc := media.NewService(eng.Repo, t.TempDir(), "http://localhost:8080")
	apiCtrl := NewAPI(eng, mediaSvc)

	// 1. GET /fse/state detects block theme, templates, parts, and theme.json
	stateResp, err := apiCtrl.handleFSEState(ctx, &rest.Request{User: u})
	if err != nil || stateResp.Status != 200 {
		t.Fatalf("handleFSEState failed: status=%d err=%v", stateResp.Status, err)
	}
	st := stateResp.Data.(map[string]any)
	if st["active_theme"] != "test-fse" || st["is_block_theme"] != true {
		t.Fatalf("expected active block theme test-fse, got %+v", st)
	}
	tpls := st["templates"].([]FSETemplateItem)
	if len(tpls) != 1 || tpls[0].Slug != "index" || tpls[0].HasOverride {
		t.Fatalf("unexpected initial templates: %+v", tpls)
	}

	// 2. PUT /fse/template saves a DB override
	saveResp, err := apiCtrl.handleFSESaveTemplate(ctx, &rest.Request{
		User: u,
		Body: map[string]any{
			"slug":    "index",
			"kind":    "wp_template",
			"title":   "Custom Home Index",
			"content": `<!-- wp:heading {"level":1} --><h1>Custom Override Heading</h1><!-- /wp:heading -->`,
		},
	})
	if err != nil || saveResp.Status != 200 {
		t.Fatalf("handleFSESaveTemplate failed: status=%d err=%v", saveResp.Status, err)
	}

	// Verify state now surfaces the DB override while preserving theme_default
	stateResp2, _ := apiCtrl.handleFSEState(ctx, &rest.Request{User: u})
	tpls2 := stateResp2.Data.(map[string]any)["templates"].([]FSETemplateItem)
	if !tpls2[0].HasOverride || !strings.Contains(tpls2[0].Content, "Custom Override Heading") || !strings.Contains(tpls2[0].ThemeDefault, "Theme Index") {
		t.Fatalf("expected DB override merged with theme_default, got %+v", tpls2[0])
	}

	// 3. PUT /fse/global-styles persists wp_global_styles JSON
	gsResp, err := apiCtrl.handleFSESaveGlobalStyles(ctx, &rest.Request{
		User: u,
		Body: map[string]any{
			"global_styles": map[string]any{
				"version": 3,
				"styles": map[string]any{
					"color": map[string]any{
						"background": "#0f172a",
						"text":       "#f8fafc",
					},
				},
			},
		},
	})
	if err != nil || gsResp.Status != 200 {
		t.Fatalf("handleFSESaveGlobalStyles failed: status=%d err=%v", gsResp.Status, err)
	}

	// 4. POST /fse/preview renders blocks + merged theme.json/global_styles CSS
	prevResp, err := apiCtrl.handleFSEPreview(ctx, &rest.Request{
		User: u,
		Body: map[string]any{
			"content": `<!-- wp:heading {"level":1} --><h1>Live Preview Title</h1><!-- /wp:heading --><!-- wp:paragraph --><p>Hello GoPress FSE</p><!-- /wp:paragraph -->`,
		},
	})
	if err != nil || prevResp.Status != 200 {
		t.Fatalf("handleFSEPreview failed: status=%d err=%v", prevResp.Status, err)
	}
	prevData := prevResp.Data.(map[string]any)
	html := prevData["html"].(string)
	if !strings.Contains(html, "Live Preview Title") || !strings.Contains(html, "Hello GoPress FSE") || !strings.Contains(html, "#0f172a") {
		t.Fatalf("expected rendered blocks and global style background in preview HTML, got: %s", html)
	}

	// 5. DELETE /fse/template resets DB override back to theme default
	resetResp, err := apiCtrl.handleFSEResetTemplate(ctx, &rest.Request{
		User:  u,
		Query: map[string]string{"slug": "index", "kind": "wp_template"},
	})
	if err != nil || resetResp.Status != 200 {
		t.Fatalf("handleFSEResetTemplate failed: status=%d err=%v", resetResp.Status, err)
	}
	stateResp3, _ := apiCtrl.handleFSEState(ctx, &rest.Request{User: u})
	tpls3 := stateResp3.Data.(map[string]any)["templates"].([]FSETemplateItem)
	if tpls3[0].HasOverride || !strings.Contains(tpls3[0].Content, "Theme Index") {
		t.Fatalf("expected template reset to theme default, got %+v", tpls3[0])
	}
}
