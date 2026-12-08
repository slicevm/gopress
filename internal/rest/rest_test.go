package rest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/options"
	"github.com/gopress/gopress/internal/query"
)

func TestRESTCoreAndPluginRouteRegistration(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	_ = wpdb.InitSQLiteSchema(ctx)

	opts := options.NewStore(wpdb, nil)
	_ = opts.Update(ctx, "blogname", "GoPress API")
	repo := query.NewRepo(wpdb)
	_, _ = repo.InsertPost(ctx, query.Post{
		PostTitle:   "REST Post",
		PostName:    "rest-post",
		PostContent: "Body text",
		PostStatus:  "publish",
		PostType:    "post",
	})

	srv := NewServer(repo, opts, nil, config.FromEnv().SiteURL)

	// 1. Built-in /wp/v2/posts
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/wp-json/wp/v2/posts", nil)
	srv.ServeREST(ctx, "/wp/v2/posts", w, req, nil)
	if w.Code != 200 || w.Header().Get("X-WP-Total") != "1" {
		t.Fatalf("unexpected /wp/v2/posts: code=%d total=%q body=%s", w.Code, w.Header().Get("X-WP-Total"), w.Body.String())
	}

	// 2. Dynamic plugin route registration (general mechanism used by plugins like CF7)
	err = srv.RegisterRoute("myplugin/v1", `/forms/(?P<id>\d+)/submit`, []string{"POST"}, func(_ context.Context, r *Request) (*Response, error) {
		return &Response{Status: 200, Data: map[string]any{"form_id": r.Params["id"], "status": "ok"}}, nil
	})
	if err != nil {
		t.Fatalf("register route: %v", err)
	}
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/wp-json/myplugin/v1/forms/42/submit", nil)
	srv.ServeREST(ctx, "/myplugin/v1/forms/42/submit", w2, req2, nil)
	if w2.Code != 200 {
		t.Fatalf("unexpected plugin route status: %d %s", w2.Code, w2.Body.String())
	}
	var payload map[string]any
	_ = json.Unmarshal(w2.Body.Bytes(), &payload)
	if payload["form_id"] != "42" {
		t.Fatalf("expected named regex param id=42, got %#v", payload)
	}
}
