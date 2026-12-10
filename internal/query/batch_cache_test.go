package query

import (
	"context"
	"testing"

	"github.com/gopress/gopress/internal/db"
)

func TestBatchMetaAndTermCachePrimingSingleQuery(t *testing.T) {
	ctx := context.Background()
	wpdb, err := db.Open("sqlite", ":memory:", "wp_")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer wpdb.Close()
	if err := wpdb.InitSQLiteSchema(ctx); err != nil {
		t.Fatalf("InitSQLiteSchema: %v", err)
	}
	repo := NewRepo(wpdb)

	// Seed 3 posts with multiple meta keys and multiple taxonomy terms
	var ids []int64
	for i, title := range []string{"Keyboard", "Mug", "Hoodie"} {
		id, err := repo.InsertPost(ctx, Post{
			PostAuthor:  1,
			PostTitle:   title,
			PostName:    slugify(title),
			PostStatus:  "publish",
			PostType:    "product",
			PostContent: "Item " + title,
		})
		if err != nil {
			t.Fatalf("InsertPost %d: %v", i, err)
		}
		ids = append(ids, id)
		_ = repo.UpdatePostMeta(ctx, id, "_price", 10*(i+1))
		_ = repo.UpdatePostMeta(ctx, id, "_sku", "SKU-"+title)
		_, _ = repo.SetObjectTerms(ctx, id, []string{"simple"}, "product_type", false)
		_, _ = repo.SetObjectTerms(ctx, id, []string{"gear"}, "product_cat", false)
	}
	// Also include a post ID with NO meta or terms to verify empty-entry priming
	noMetaID, err := repo.InsertPost(ctx, Post{PostAuthor: 1, PostTitle: "Empty", PostName: "empty", PostStatus: "publish", PostType: "product"})
	if err != nil {
		t.Fatalf("InsertPost empty: %v", err)
	}
	allIDs := append(ids, noMetaID)

	var queryCount int
	wpdb.SetTracer(func(_ db.QueryTrace) { queryCount++ })
	defer wpdb.SetTracer(nil)

	// 1. Batch posts: must execute exactly 1 SQL query
	queryCount = 0
	postsMap, err := repo.GetPostsBatch(ctx, allIDs)
	if err != nil {
		t.Fatalf("GetPostsBatch: %v", err)
	}
	if queryCount != 1 {
		t.Fatalf("GetPostsBatch executed %d SQL queries, want 1", queryCount)
	}
	if len(postsMap) != 4 || postsMap[ids[0]].PostTitle != "Keyboard" {
		t.Fatalf("unexpected postsMap: %+v", postsMap)
	}

	// 2. Batch postmeta: must execute exactly 1 SQL query for all 4 posts
	queryCount = 0
	metaMap, err := repo.GetPostMetaBatch(ctx, allIDs)
	if err != nil {
		t.Fatalf("GetPostMetaBatch: %v", err)
	}
	if queryCount != 1 {
		t.Fatalf("GetPostMetaBatch executed %d SQL queries, want 1", queryCount)
	}
	if got := metaMap[ids[1]]["_sku"]; len(got) != 1 || got[0] != "SKU-Mug" {
		t.Fatalf("unexpected metaMap[%d][_sku]: %+v", ids[1], got)
	}
	if _, ok := metaMap[noMetaID]; !ok {
		t.Fatalf("expected empty entry for post %d in metaMap", noMetaID)
	}

	// 3. Batch object terms: must execute exactly 1 SQL query across all 4 posts and all taxonomies
	queryCount = 0
	termMap, err := repo.GetObjectTermsBatch(ctx, allIDs, nil)
	if err != nil {
		t.Fatalf("GetObjectTermsBatch: %v", err)
	}
	if queryCount != 1 {
		t.Fatalf("GetObjectTermsBatch executed %d SQL queries, want 1", queryCount)
	}
	if got := termMap[ids[2]]["product_cat"]; len(got) != 1 || got[0].Slug != "gear" {
		t.Fatalf("unexpected termMap[%d][product_cat]: %+v", ids[2], got)
	}
	if got := termMap[ids[0]]["product_type"]; len(got) != 1 || got[0].Slug != "simple" {
		t.Fatalf("unexpected termMap[%d][product_type]: %+v", ids[0], got)
	}
	if _, ok := termMap[noMetaID]; !ok {
		t.Fatalf("expected empty entry for post %d in termMap", noMetaID)
	}
}
