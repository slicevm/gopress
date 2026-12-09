package query

import (
	"context"
	"fmt"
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

func TestAdvancedWPQueryAndCRUDHooks(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("schema: %v", err)
	}
	reg := hooks.New()
	repo := NewRepo(wpdb)

	var hookLog []string
	for _, hName := range []string{"transition_post_status", "save_post_post", "save_post", "wp_trash_post", "before_delete_post", "delete_post"} {
		hn := hName
		reg.AddAction(hn, "test", 10, func(_ context.Context, _ ...any) error {
			hookLog = append(hookLog, hn)
			return nil
		})
	}

	id1, err := repo.InsertPostWithHooks(ctx, Post{PostTitle: "Alpha", PostName: "alpha", PostType: "post", PostStatus: "publish"}, reg)
	if err != nil {
		t.Fatalf("insert 1: %v", err)
	}
	id2, _ := repo.InsertPost(ctx, Post{PostTitle: "Beta", PostName: "beta", PostType: "post", PostStatus: "publish"})
	id3, _ := repo.InsertPost(ctx, Post{PostTitle: "Gamma", PostName: "gamma", PostType: "post", PostStatus: "publish"})

	_ = repo.UpdatePostMeta(ctx, id1, "price", "10")
	_ = repo.UpdatePostMeta(ctx, id2, "price", "50")
	_ = repo.UpdatePostMeta(ctx, id3, "price", "200")
	_ = repo.UpdatePostMeta(ctx, id1, "featured", "yes")
	_, _ = repo.AddPostMeta(ctx, id2, "tag_note", "v1", false)
	_, _ = repo.AddPostMeta(ctx, id2, "tag_note", "v2", false)

	// 1. post__in + orderby=post__in exact sequence
	qIn, err := repo.Execute(ctx, QueryArgs{PostType: []string{"post"}, PostIn: []int64{id3, id1}, OrderBy: "post__in"}, nil, false)
	if err != nil || len(qIn.Posts) != 2 || qIn.Posts[0].ID != id3 || qIn.Posts[1].ID != id1 {
		t.Fatalf("post__in ordering failed: %#v err=%v", qIn.Posts, err)
	}

	// 2. post__not_in
	qNotIn, err := repo.Execute(ctx, QueryArgs{PostType: []string{"post"}, PostNotIn: []int64{id2}}, nil, false)
	if err != nil || len(qNotIn.Posts) != 2 {
		t.Fatalf("post__not_in failed: count=%d err=%v", len(qNotIn.Posts), err)
	}

	// 3. meta_query OR + NUMERIC BETWEEN + NOT EXISTS
	qOR, err := repo.Execute(ctx, QueryArgs{
		PostType:     []string{"post"},
		MetaRelation: "OR",
		MetaQuery: []MetaClause{
			{Key: "featured", Value: "yes", Compare: "="},
			{Key: "price", Values: []string{"150", "250"}, Compare: "BETWEEN", Type: "NUMERIC"},
		},
		MetaKey: "price",
		OrderBy: "meta_value_num",
		Order:   "DESC",
	}, nil, false)
	if err != nil || len(qOR.Posts) != 2 || qOR.Posts[0].ID != id3 || qOR.Posts[1].ID != id1 {
		t.Fatalf("meta OR + BETWEEN + meta_value_num failed: %#v err=%v", qOR.Posts, err)
	}

	qNotExists, err := repo.Execute(ctx, QueryArgs{
		PostType:  []string{"post"},
		MetaQuery: []MetaClause{{Key: "featured", Compare: "NOT EXISTS"}},
	}, nil, false)
	if err != nil || len(qNotExists.Posts) != 2 {
		t.Fatalf("meta NOT EXISTS failed: count=%d err=%v", len(qNotExists.Posts), err)
	}

	// 4. Terms + SetObjectTerms + TaxQuery OR & NOT IN + TermMeta
	_, _ = repo.SetObjectTerms(ctx, id1, []string{"Go", "Systems"}, "category", false)
	_, _ = repo.SetObjectTerms(ctx, id2, []string{"Databases"}, "category", false)
	termGo, err := repo.GetTermBy(ctx, "slug", "go", "category")
	if err != nil || termGo == nil || termGo.Count != 1 {
		t.Fatalf("GetTermBy/count failed: %#v err=%v", termGo, err)
	}
	_ = repo.UpdateTermMeta(ctx, termGo.TermID, "icon", "gopher")
	icon, _ := repo.GetTermMeta(ctx, termGo.TermID, "icon", true)
	if icon != "gopher" {
		t.Fatalf("term meta failed: got %v", icon)
	}

	qTaxNotIn, err := repo.Execute(ctx, QueryArgs{
		PostType: []string{"post"},
		TaxQuery: []TaxClause{{Taxonomy: "category", Field: "slug", Terms: []string{"go"}, Operator: "NOT IN"}},
	}, nil, false)
	if err != nil || len(qTaxNotIn.Posts) != 2 {
		t.Fatalf("tax NOT IN failed: count=%d err=%v", len(qTaxNotIn.Posts), err)
	}

	// 4b. TaxQuery by term_taxonomy_id + multi-column space-separated orderby ("menu_order title")
	qTaxTTID, err := repo.Execute(ctx, QueryArgs{
		PostType: []string{"post"},
		TaxQuery: []TaxClause{{Taxonomy: "category", Field: "term_taxonomy_id", Terms: []string{fmt.Sprint(termGo.TermTaxonomyID)}, Operator: "IN"}},
		OrderBy:  "menu_order title",
		Order:    "ASC",
	}, nil, false)
	if err != nil || len(qTaxTTID.Posts) != 1 || qTaxTTID.Posts[0].ID != id1 {
		t.Fatalf("tax term_taxonomy_id + multi-column orderby failed: count=%d err=%v", len(qTaxTTID.Posts), err)
	}
	// Non-numeric term_taxonomy_id in NOT IN must safely be a no-op (not exclude valid posts)
	qTaxNullNotIn, err := repo.Execute(ctx, QueryArgs{
		PostType: []string{"post"},
		TaxQuery: []TaxClause{{Taxonomy: "category", Field: "term_taxonomy_id", Terms: []string{"null", ""}, Operator: "NOT IN"}},
		OrderBy:  "menu_order title",
		Order:    "ASC",
	}, nil, false)
	if err != nil || len(qTaxNullNotIn.Posts) != 3 {
		t.Fatalf("tax NOT IN with empty/null IDs failed: count=%d err=%v", len(qTaxNullNotIn.Posts), err)
	}

	// 5. Update, Trash, Force Delete hooks + DeletePostMeta
	_, _ = repo.DeletePostMeta(ctx, id2, "tag_note", "v1")
	remMeta, _ := repo.GetPostMeta(ctx, id2, "tag_note", false)
	if list, ok := remMeta.([]any); !ok || len(list) != 1 || list[0] != "v2" {
		t.Fatalf("DeletePostMeta selective failed: %#v", remMeta)
	}

	if _, err := repo.UpdatePost(ctx, Post{ID: id1, PostTitle: "Alpha v2", PostStatus: "draft"}, reg); err != nil {
		t.Fatalf("UpdatePost: %v", err)
	}
	if _, err := repo.TrashPost(ctx, id1, reg); err != nil {
		t.Fatalf("TrashPost: %v", err)
	}
	if _, err := repo.DeletePost(ctx, id1, true, reg); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	if p, _ := repo.GetPost(ctx, id1); p != nil {
		t.Fatalf("expected post %d deleted", id1)
	}
	if len(hookLog) < 6 {
		t.Fatalf("expected full CRUD hook sequence, got %v", hookLog)
	}
}
