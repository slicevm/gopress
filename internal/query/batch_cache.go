package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/gopress/gopress/internal/phpser"
)

func dedupPositiveIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func makeInPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	ph := make([]string, n)
	for i := range ph {
		ph[i] = "?"
	}
	return strings.Join(ph, ",")
}

// GetPostsBatch fetches multiple posts in a single parameterized `IN (...)` query (canonical `_prime_post_caches`).
func (r *Repo) GetPostsBatch(ctx context.Context, ids []int64) (map[int64]Post, error) {
	clean := dedupPositiveIDs(ids)
	out := make(map[int64]Post, len(clean))
	if len(clean) == 0 {
		return out, nil
	}
	args := make([]any, len(clean))
	for i, id := range clean {
		args[i] = id
	}
	tbl := r.wpdb.MustTable("posts")
	rows, err := r.wpdb.GetResults(ctx, "SELECT * FROM `"+tbl+"` WHERE ID IN ("+makeInPlaceholders(len(clean))+")", args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		p := rowToPost(row)
		if p.ID > 0 {
			out[p.ID] = p
		}
	}
	return out, nil
}

// GetPostMetaBatch fetches all postmeta for a batch of post IDs in a single `IN (...)` query
// (canonical WordPress `update_meta_cache('post', $ids)` / `update_postmeta_cache($ids)`).
func (r *Repo) GetPostMetaBatch(ctx context.Context, postIDs []int64) (map[int64]map[string][]any, error) {
	clean := dedupPositiveIDs(postIDs)
	out := make(map[int64]map[string][]any, len(clean))
	if len(clean) == 0 {
		return out, nil
	}
	args := make([]any, len(clean))
	for i, id := range clean {
		out[id] = make(map[string][]any)
		args[i] = id
	}
	tbl := r.wpdb.MustTable("postmeta")
	rows, err := r.wpdb.GetResults(ctx,
		"SELECT post_id, meta_key, meta_value FROM `"+tbl+"` WHERE post_id IN ("+makeInPlaceholders(len(clean))+") ORDER BY meta_id ASC",
		args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		pid := asInt64(row["post_id"])
		if _, exists := out[pid]; !exists {
			out[pid] = make(map[string][]any)
		}
		k := asStr(row["meta_key"])
		out[pid][k] = append(out[pid][k], phpser.MaybeUnserialize(asStr(row["meta_value"])))
	}
	return out, nil
}

// GetTermMetaBatch fetches all termmeta for a batch of term IDs in a single `IN (...)` query
// (canonical WordPress `update_meta_cache('term', $ids)`).
func (r *Repo) GetTermMetaBatch(ctx context.Context, termIDs []int64) (map[int64]map[string][]any, error) {
	clean := dedupPositiveIDs(termIDs)
	out := make(map[int64]map[string][]any, len(clean))
	if len(clean) == 0 {
		return out, nil
	}
	args := make([]any, len(clean))
	for i, id := range clean {
		out[id] = make(map[string][]any)
		args[i] = id
	}
	tbl := r.wpdb.MustTable("termmeta")
	rows, err := r.wpdb.GetResults(ctx,
		"SELECT term_id, meta_key, meta_value FROM `"+tbl+"` WHERE term_id IN ("+makeInPlaceholders(len(clean))+") ORDER BY meta_id ASC",
		args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		tid := asInt64(row["term_id"])
		if _, exists := out[tid]; !exists {
			out[tid] = make(map[string][]any)
		}
		k := asStr(row["meta_key"])
		out[tid][k] = append(out[tid][k], phpser.MaybeUnserialize(asStr(row["meta_value"])))
	}
	return out, nil
}

// GetObjectTermsBatch fetches taxonomy terms for a batch of object IDs in a single `IN (...)` query
// (canonical WordPress `update_object_term_cache($object_ids, $object_type)`).
func (r *Repo) GetObjectTermsBatch(ctx context.Context, objectIDs []int64, taxonomies []string) (map[int64]map[string][]Term, error) {
	clean := dedupPositiveIDs(objectIDs)
	out := make(map[int64]map[string][]Term, len(clean))
	if len(clean) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(clean)+len(taxonomies))
	for _, id := range clean {
		out[id] = make(map[string][]Term)
		args = append(args, id)
	}
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	tRel := r.wpdb.MustTable("term_relationships")

	q := fmt.Sprintf(
		"SELECT tr.object_id, t.term_id, tt.term_taxonomy_id, t.name, t.slug, tt.taxonomy, tt.description, tt.parent, tt.count "+
			"FROM `%s` t INNER JOIN `%s` tt ON t.term_id = tt.term_id "+
			"INNER JOIN `%s` tr ON tr.term_taxonomy_id = tt.term_taxonomy_id "+
			"WHERE tr.object_id IN (%s)",
		tTerms, tTax, tRel, makeInPlaceholders(len(clean)),
	)
	var cleanTax []string
	for _, tx := range taxonomies {
		tx = strings.TrimSpace(tx)
		if tx != "" {
			cleanTax = append(cleanTax, tx)
		}
	}
	if len(cleanTax) > 0 {
		q += " AND tt.taxonomy IN (" + makeInPlaceholders(len(cleanTax)) + ")"
		for _, tx := range cleanTax {
			args = append(args, tx)
		}
	}
	q += " ORDER BY tr.term_order ASC, t.name ASC"

	rows, err := r.wpdb.GetResults(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		oid := asInt64(row["object_id"])
		if _, exists := out[oid]; !exists {
			out[oid] = make(map[string][]Term)
		}
		term := Term{
			TermID:         asInt64(row["term_id"]),
			TermTaxonomyID: asInt64(row["term_taxonomy_id"]),
			Name:           asStr(row["name"]),
			Slug:           asStr(row["slug"]),
			Taxonomy:       asStr(row["taxonomy"]),
			Description:    asStr(row["description"]),
			Parent:         asInt64(row["parent"]),
			Count:          asInt64(row["count"]),
		}
		out[oid][term.Taxonomy] = append(out[oid][term.Taxonomy], term)
	}
	return out, nil
}
