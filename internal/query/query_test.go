package query

import (
	"context"
	"testing"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
)

func TestWPQueryFiltersMetaAndLoop(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}

	repo := NewRepo(wpdb)
	pid1, err := repo.InsertPost(ctx, Post{
		PostTitle:   "First Post",
		PostName:    "first-post",
		PostContent: "Hello GoPress",
		PostDate:    "2026-12-01 10:00:00",
	})
	if err != nil {
		t.Fatalf("insert 1: %v", err)
	}
	_, _ = repo.InsertPost(ctx, Post{
		PostTitle:   "Second Post",
		PostName:    "second-post",
		PostContent: "SliceVM rocks",
		PostDate:    "2026-12-02 10:00:00",
	})
	_ = repo.UpdatePostMeta(ctx, pid1, "article_subtitle", "Subtitle 1")

	reg := hooks.New()
	preFired := false
	reg.AddAction("pre_get_posts", "test_pre", 10, func(_ context.Context, _ ...any) error {
		preFired = true
		return nil
	})

	// MetaQuery lookup
	q, err := repo.Execute(ctx, QueryArgs{
		PostType: []string{"post"},
		MetaQuery: []MetaClause{
			{Key: "article_subtitle", Value: "Subtitle 1", Compare: "="},
		},
	}, reg, true)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !preFired {
		t.Fatalf("expected pre_get_posts to fire")
	}
	if q.PostCount != 1 || q.FoundPosts != 1 || q.Posts[0].PostName != "first-post" {
		t.Fatalf("unexpected meta query result: %#v", q.Posts)
	}

	// Loop traversal
	var seen []string
	for q.HavePosts() {
		p := q.ThePost()
		seen = append(seen, p.PostTitle)
	}
	if len(seen) != 1 || seen[0] != "First Post" {
		t.Fatalf("unexpected loop output: %v", seen)
	}
}

func TestAmbiguousSlugPageThenPostFallback(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}
	repo := NewRepo(wpdb)
	if _, err := repo.InsertPost(ctx, Post{PostTitle: "About Page", PostName: "about", PostType: "page", PostStatus: "publish"}); err != nil {
		t.Fatalf("insert page: %v", err)
	}
	if _, err := repo.InsertPost(ctx, Post{PostTitle: "Hello Post", PostName: "hello-world", PostType: "post", PostStatus: "publish"}); err != nil {
		t.Fatalf("insert post: %v", err)
	}

	// Page slug resolves as IsPage
	qPage, err := repo.Execute(ctx, QueryArgs{PageName: "about", AmbiguousSlug: true}, nil, true)
	if err != nil || !qPage.IsPage || qPage.IsSingle || qPage.PostCount != 1 {
		t.Fatalf("expected page match, got isPage=%v isSingle=%v count=%d err=%v", qPage.IsPage, qPage.IsSingle, qPage.PostCount, err)
	}

	// Post slug under /%postname%/ falls back cleanly from page -> post (IsSingle=true)
	qPost, err := repo.Execute(ctx, QueryArgs{PageName: "hello-world", AmbiguousSlug: true}, nil, true)
	if err != nil || !qPost.IsSingle || qPost.IsPage || qPost.PostCount != 1 || qPost.Posts[0].PostName != "hello-world" {
		t.Fatalf("expected post fallback match, got isSingle=%v isPage=%v count=%d err=%v", qPost.IsSingle, qPost.IsPage, qPost.PostCount, err)
	}
}
