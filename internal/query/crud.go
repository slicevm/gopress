package query

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/phpser"
)

func buildMetaSubquery(tMeta string, mc MetaClause) (string, []any) {
	op := strings.ToUpper(strings.TrimSpace(mc.Compare))
	if op == "" {
		if len(mc.Values) > 0 {
			op = "IN"
		} else {
			op = "="
		}
	}

	valCol := "pm.meta_value"
	isNumeric := false
	switch strings.ToUpper(strings.TrimSpace(mc.Type)) {
	case "NUMERIC", "SIGNED", "UNSIGNED":
		valCol = "CAST(pm.meta_value AS SIGNED)"
		isNumeric = true
	case "DECIMAL":
		valCol = "CAST(pm.meta_value AS DECIMAL(20,6))"
		isNumeric = true
	}

	coerceVal := func(s string) any {
		if isNumeric {
			if n, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
				return n
			}
		}
		return s
	}

	switch op {
	case "EXISTS":
		return fmt.Sprintf("EXISTS (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ?)", tMeta), []any{mc.Key}
	case "NOT EXISTS":
		return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ?)", tMeta), []any{mc.Key}
	case "IN", "NOT IN":
		vals := mc.Values
		if len(vals) == 0 && mc.Value != "" {
			vals = strings.Split(mc.Value, ",")
		}
		if len(vals) == 0 {
			return "", nil
		}
		ph := make([]string, len(vals))
		args := make([]any, 0, len(vals)+1)
		args = append(args, mc.Key)
		for i, v := range vals {
			ph[i] = "?"
			args = append(args, coerceVal(strings.TrimSpace(v)))
		}
		prefix := "EXISTS"
		if op == "NOT IN" {
			prefix = "NOT EXISTS"
		}
		return fmt.Sprintf("%s (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ? AND %s IN (%s))",
			prefix, tMeta, valCol, strings.Join(ph, ",")), args
	case "BETWEEN", "NOT BETWEEN":
		vals := mc.Values
		if len(vals) < 2 && mc.Value != "" {
			vals = strings.Split(mc.Value, ",")
		}
		if len(vals) < 2 {
			return "", nil
		}
		prefix := "EXISTS"
		if op == "NOT BETWEEN" {
			prefix = "NOT EXISTS"
		}
		return fmt.Sprintf("%s (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ? AND %s BETWEEN ? AND ?)",
			prefix, tMeta, valCol), []any{mc.Key, coerceVal(strings.TrimSpace(vals[0])), coerceVal(strings.TrimSpace(vals[1]))}
	case "LIKE", "NOT LIKE":
		val := mc.Value
		if !strings.Contains(val, "%") {
			val = "%" + val + "%"
		}
		prefix := "EXISTS"
		if op == "NOT LIKE" {
			prefix = "NOT EXISTS"
		}
		return fmt.Sprintf("%s (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ? AND pm.meta_value LIKE ?)",
			prefix, tMeta), []any{mc.Key, val}
	default:
		cmp := safeMetaCompare(op)
		return fmt.Sprintf("EXISTS (SELECT 1 FROM `%s` pm WHERE pm.post_id = p.ID AND pm.meta_key = ? AND %s %s ?)",
			tMeta, valCol, cmp), []any{mc.Key, coerceVal(mc.Value)}
	}
}

// ============================================================================
// Post CRUD with WordPress Lifecycle Hooks
// ============================================================================

// InsertPostWithHooks inserts a post and fires transition_post_status, save_post_{type}, save_post, and wp_insert_post.
func (r *Repo) InsertPostWithHooks(ctx context.Context, p Post, h *hooks.Registry) (int64, error) {
	if p.PostName == "" && p.PostTitle != "" {
		p.PostName = slugify(p.PostTitle)
	}
	id, err := r.InsertPost(ctx, p)
	if err != nil {
		return 0, err
	}
	saved, _ := r.GetPost(ctx, id)
	if saved == nil {
		p.ID = id
		saved = &p
	}
	if h != nil {
		_ = h.DoAction(ctx, "transition_post_status", saved.PostStatus, "new", saved)
		_ = h.DoAction(ctx, "save_post_"+saved.PostType, id, saved, false)
		_ = h.DoAction(ctx, "save_post", id, saved, false)
		_ = h.DoAction(ctx, "wp_insert_post", id, saved, false)
	}
	return id, nil
}

// UpdatePost mimics wp_update_post() with full status transition and save_post hooks.
func (r *Repo) UpdatePost(ctx context.Context, p Post, h *hooks.Registry) (int64, error) {
	if p.ID <= 0 {
		return r.InsertPostWithHooks(ctx, p, h)
	}
	existing, err := r.GetPost(ctx, p.ID)
	if err != nil || existing == nil {
		return 0, fmt.Errorf("post %d not found", p.ID)
	}
	oldStatus := existing.PostStatus
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	updates := map[string]any{
		"post_modified":     now,
		"post_modified_gmt": now,
	}
	if p.PostTitle != "" {
		updates["post_title"] = p.PostTitle
	}
	if p.PostContent != "" {
		updates["post_content"] = p.PostContent
	}
	if p.PostExcerpt != "" {
		updates["post_excerpt"] = p.PostExcerpt
	}
	if p.PostStatus != "" {
		updates["post_status"] = p.PostStatus
	}
	if p.PostName != "" {
		updates["post_name"] = p.PostName
	}
	if p.PostType != "" {
		updates["post_type"] = p.PostType
	}
	if p.PostAuthor > 0 {
		updates["post_author"] = p.PostAuthor
	}
	if p.CommentStatus != "" {
		updates["comment_status"] = p.CommentStatus
	}

	tbl := r.wpdb.MustTable("posts")
	if _, err := r.wpdb.Update(ctx, tbl, updates, map[string]any{"ID": p.ID}); err != nil {
		return 0, err
	}
	r.notifyMutate("posts")
	updated, _ := r.GetPost(ctx, p.ID)
	if updated == nil {
		updated = existing
	}
	if h != nil {
		if updated.PostStatus != oldStatus {
			_ = h.DoAction(ctx, "transition_post_status", updated.PostStatus, oldStatus, updated)
		}
		_ = h.DoAction(ctx, "save_post_"+updated.PostType, p.ID, updated, true)
		_ = h.DoAction(ctx, "save_post", p.ID, updated, true)
		_ = h.DoAction(ctx, "wp_insert_post", p.ID, updated, true)
	}
	return p.ID, nil
}

// TrashPost mimics wp_trash_post($post_id).
func (r *Repo) TrashPost(ctx context.Context, id int64, h *hooks.Registry) (*Post, error) {
	post, err := r.GetPost(ctx, id)
	if err != nil || post == nil {
		return nil, err
	}
	oldStatus := post.PostStatus
	if h != nil {
		_ = h.DoAction(ctx, "wp_trash_post", id, oldStatus)
	}
	_ = r.UpdatePostMeta(ctx, id, "_wp_trash_meta_status", oldStatus)
	_ = r.UpdatePostMeta(ctx, id, "_wp_trash_meta_time", time.Now().Unix())
	tbl := r.wpdb.MustTable("posts")
	if _, err := r.wpdb.Update(ctx, tbl, map[string]any{"post_status": "trash"}, map[string]any{"ID": id}); err != nil {
		return nil, err
	}
	r.notifyMutate("posts")
	post.PostStatus = "trash"
	if h != nil {
		_ = h.DoAction(ctx, "transition_post_status", "trash", oldStatus, post)
		_ = h.DoAction(ctx, "trashed_post", id, oldStatus)
	}
	return post, nil
}

// DeletePost mimics wp_delete_post($post_id, $force_delete).
func (r *Repo) DeletePost(ctx context.Context, id int64, force bool, h *hooks.Registry) (*Post, error) {
	post, err := r.GetPost(ctx, id)
	if err != nil || post == nil {
		return nil, err
	}
	if !force && post.PostStatus != "trash" && (post.PostType == "post" || post.PostType == "page") {
		return r.TrashPost(ctx, id, h)
	}
	if h != nil {
		_ = h.DoAction(ctx, "before_delete_post", id, post)
	}
	tPosts := r.wpdb.MustTable("posts")
	tMeta := r.wpdb.MustTable("postmeta")
	tRel := r.wpdb.MustTable("term_relationships")
	_, _ = r.wpdb.Delete(ctx, tMeta, map[string]any{"post_id": id})
	_, _ = r.wpdb.Delete(ctx, tRel, map[string]any{"object_id": id})
	if _, err := r.wpdb.Delete(ctx, tPosts, map[string]any{"ID": id}); err != nil {
		return nil, err
	}
	r.notifyMutate("posts")
	if h != nil {
		_ = h.DoAction(ctx, "delete_post", id, post)
		_ = h.DoAction(ctx, "deleted_post", id, post)
	}
	return post, nil
}

// ============================================================================
// Post Meta CRUD (add_post_meta / delete_post_meta)
// ============================================================================

// AddPostMeta mimics add_post_meta($post_id, $key, $value, $unique).
func (r *Repo) AddPostMeta(ctx context.Context, postID int64, key string, value any, unique bool) (int64, error) {
	tbl := r.wpdb.MustTable("postmeta")
	if unique {
		existing, err := r.wpdb.GetVar(ctx, "SELECT meta_id FROM `"+tbl+"` WHERE post_id = ? AND meta_key = ? LIMIT 1", postID, key)
		if err != nil {
			return 0, err
		}
		if existing != nil {
			return 0, nil
		}
	}
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return 0, err
	}
	id, err := r.wpdb.Insert(ctx, tbl, map[string]any{
		"post_id":    postID,
		"meta_key":   key,
		"meta_value": raw,
	})
	if err == nil && key != "_edit_lock" {
		r.notifyMutate("posts")
	}
	return id, err
}

// DeletePostMeta mimics delete_post_meta($post_id, $key, $value).
func (r *Repo) DeletePostMeta(ctx context.Context, postID int64, key string, value any) (bool, error) {
	tbl := r.wpdb.MustTable("postmeta")
	where := map[string]any{"post_id": postID, "meta_key": key}
	if value != nil && value != "" {
		raw, err := phpser.MaybeSerialize(value)
		if err == nil {
			where["meta_value"] = raw
		}
	}
	aff, err := r.wpdb.Delete(ctx, tbl, where)
	if err == nil && aff > 0 && key != "_edit_lock" {
		r.notifyMutate("posts")
	}
	return aff > 0, err
}

// ============================================================================
// Terms & Term Meta CRUD
// ============================================================================

// GetTerm mimics get_term($term_id, $taxonomy).
func (r *Repo) GetTerm(ctx context.Context, termID int64, taxonomy string) (*Term, error) {
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	q := fmt.Sprintf(
		"SELECT t.term_id, tt.term_taxonomy_id, t.name, t.slug, tt.taxonomy, tt.description, tt.parent, tt.count "+
			"FROM `%s` t INNER JOIN `%s` tt ON t.term_id = tt.term_id WHERE t.term_id = ?",
		tTerms, tTax,
	)
	args := []any{termID}
	if taxonomy != "" {
		q += " AND tt.taxonomy = ?"
		args = append(args, taxonomy)
	}
	q += " LIMIT 1"
	rows, err := r.wpdb.GetResults(ctx, q, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ts := rowsToTerms(rows)
	return &ts[0], nil
}

// GetTermBy mimics get_term_by($field, $value, $taxonomy).
func (r *Repo) GetTermBy(ctx context.Context, field, value, taxonomy string) (*Term, error) {
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	col := "t.slug"
	switch strings.ToLower(field) {
	case "id", "term_id":
		col = "t.term_id"
	case "name":
		col = "t.name"
	case "term_taxonomy_id":
		col = "tt.term_taxonomy_id"
	}
	q := fmt.Sprintf(
		"SELECT t.term_id, tt.term_taxonomy_id, t.name, t.slug, tt.taxonomy, tt.description, tt.parent, tt.count "+
			"FROM `%s` t INNER JOIN `%s` tt ON t.term_id = tt.term_id WHERE %s = ?",
		tTerms, tTax, col,
	)
	args := []any{value}
	if taxonomy != "" {
		q += " AND tt.taxonomy = ?"
		args = append(args, taxonomy)
	}
	q += " LIMIT 1"
	rows, err := r.wpdb.GetResults(ctx, q, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ts := rowsToTerms(rows)
	return &ts[0], nil
}

// InsertTerm mimics wp_insert_term($term, $taxonomy, $args).
func (r *Repo) InsertTerm(ctx context.Context, name, taxonomy, slug, description string, parent int64) (*Term, error) {
	if slug == "" {
		slug = slugify(name)
	}
	if existing, _ := r.GetTermBy(ctx, "slug", slug, taxonomy); existing != nil {
		return existing, nil
	}
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	termID, err := r.wpdb.Insert(ctx, tTerms, map[string]any{
		"name":       name,
		"slug":       slug,
		"term_group": 0,
	})
	if err != nil {
		return nil, err
	}
	ttID, err := r.wpdb.Insert(ctx, tTax, map[string]any{
		"term_id":     termID,
		"taxonomy":    taxonomy,
		"description": description,
		"parent":      parent,
		"count":       0,
	})
	if err != nil {
		return nil, err
	}
	r.notifyMutate("terms")
	return &Term{
		TermID:         termID,
		TermTaxonomyID: ttID,
		Name:           name,
		Slug:           slug,
		Taxonomy:       taxonomy,
		Description:    description,
		Parent:         parent,
		Count:          0,
	}, nil
}

// DeleteTerm mimics wp_delete_term($term_id, $taxonomy).
func (r *Repo) DeleteTerm(ctx context.Context, termID int64, taxonomy string) (bool, error) {
	term, err := r.GetTerm(ctx, termID, taxonomy)
	if err != nil || term == nil {
		return false, err
	}
	tRel := r.wpdb.MustTable("term_relationships")
	tTax := r.wpdb.MustTable("term_taxonomy")
	tTerms := r.wpdb.MustTable("terms")
	tMeta := r.wpdb.MustTable("termmeta")
	_, _ = r.wpdb.Delete(ctx, tRel, map[string]any{"term_taxonomy_id": term.TermTaxonomyID})
	_, _ = r.wpdb.Delete(ctx, tTax, map[string]any{"term_taxonomy_id": term.TermTaxonomyID})
	_, _ = r.wpdb.Delete(ctx, tMeta, map[string]any{"term_id": termID})
	_, err = r.wpdb.Delete(ctx, tTerms, map[string]any{"term_id": termID})
	if err == nil {
		r.notifyMutate("terms")
	}
	return err == nil, err
}

// SetObjectTerms mimics wp_set_object_terms($object_id, $terms, $taxonomy, $append).
func (r *Repo) SetObjectTerms(ctx context.Context, objectID int64, terms []string, taxonomy string, appendMode bool) ([]int64, error) {
	tRel := r.wpdb.MustTable("term_relationships")
	tTax := r.wpdb.MustTable("term_taxonomy")

	if !appendMode {
		existing, _ := r.GetObjectTerms(ctx, objectID, taxonomy)
		for _, et := range existing {
			_, _ = r.wpdb.Delete(ctx, tRel, map[string]any{"object_id": objectID, "term_taxonomy_id": et.TermTaxonomyID})
			r.recountTermTaxonomy(ctx, et.TermTaxonomyID)
		}
	}

	var ttIDs []int64
	for _, raw := range terms {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var term *Term
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			term, _ = r.GetTerm(ctx, id, taxonomy)
		}
		if term == nil {
			term, _ = r.GetTermBy(ctx, "slug", raw, taxonomy)
		}
		if term == nil {
			term, _ = r.GetTermBy(ctx, "name", raw, taxonomy)
		}
		if term == nil {
			var err error
			term, err = r.InsertTerm(ctx, raw, taxonomy, slugify(raw), "", 0)
			if err != nil {
				return ttIDs, err
			}
		}
		exists, _ := r.wpdb.GetVar(ctx, "SELECT object_id FROM `"+tRel+"` WHERE object_id = ? AND term_taxonomy_id = ? LIMIT 1", objectID, term.TermTaxonomyID)
		if exists == nil {
			_, _ = r.wpdb.Insert(ctx, tRel, map[string]any{
				"object_id":        objectID,
				"term_taxonomy_id": term.TermTaxonomyID,
				"term_order":       0,
			})
			r.recountTermTaxonomy(ctx, term.TermTaxonomyID)
		}
		ttIDs = append(ttIDs, term.TermTaxonomyID)
	}
	_ = tTax
	r.notifyMutate("terms")
	return ttIDs, nil
}

func (r *Repo) recountTermTaxonomy(ctx context.Context, ttID int64) {
	tRel := r.wpdb.MustTable("term_relationships")
	tTax := r.wpdb.MustTable("term_taxonomy")
	cnt, err := r.wpdb.GetVar(ctx, "SELECT COUNT(*) FROM `"+tRel+"` WHERE term_taxonomy_id = ?", ttID)
	if err == nil {
		_, _ = r.wpdb.Update(ctx, tTax, map[string]any{"count": asInt64(cnt)}, map[string]any{"term_taxonomy_id": ttID})
	}
}

// GetTermMeta mimics get_term_meta($term_id, $key, $single).
func (r *Repo) GetTermMeta(ctx context.Context, termID int64, key string, single bool) (any, error) {
	tbl := r.wpdb.MustTable("termmeta")
	if key == "" {
		rows, err := r.wpdb.GetResults(ctx, "SELECT meta_key, meta_value FROM `"+tbl+"` WHERE term_id = ?", termID)
		if err != nil {
			return nil, err
		}
		all := make(map[string][]any)
		for _, row := range rows {
			k := fmt.Sprint(row["meta_key"])
			all[k] = append(all[k], phpser.MaybeUnserialize(fmt.Sprint(row["meta_value"])))
		}
		return all, nil
	}
	rows, err := r.wpdb.GetResults(ctx, "SELECT meta_value FROM `"+tbl+"` WHERE term_id = ? AND meta_key = ?", termID, key)
	if err != nil {
		return nil, err
	}
	if single {
		if len(rows) == 0 {
			return "", nil
		}
		return phpser.MaybeUnserialize(fmt.Sprint(rows[0]["meta_value"])), nil
	}
	vals := make([]any, 0, len(rows))
	for _, row := range rows {
		vals = append(vals, phpser.MaybeUnserialize(fmt.Sprint(row["meta_value"])))
	}
	return vals, nil
}

// UpdateTermMeta mimics update_term_meta($term_id, $key, $value).
func (r *Repo) UpdateTermMeta(ctx context.Context, termID int64, key string, value any) error {
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return err
	}
	tbl := r.wpdb.MustTable("termmeta")
	existing, err := r.wpdb.GetVar(ctx, "SELECT meta_id FROM `"+tbl+"` WHERE term_id = ? AND meta_key = ? LIMIT 1", termID, key)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err = r.wpdb.Insert(ctx, tbl, map[string]any{"term_id": termID, "meta_key": key, "meta_value": raw})
		if err == nil {
			r.notifyMutate("terms")
		}
		return err
	}
	aff, err := r.wpdb.Update(ctx, tbl, map[string]any{"meta_value": raw}, map[string]any{"term_id": termID, "meta_key": key})
	if err == nil && aff > 0 {
		r.notifyMutate("terms")
	}
	return err
}

// DeleteTermMeta mimics delete_term_meta($term_id, $key, $value).
func (r *Repo) DeleteTermMeta(ctx context.Context, termID int64, key string, value any) (bool, error) {
	tbl := r.wpdb.MustTable("termmeta")
	where := map[string]any{"term_id": termID, "meta_key": key}
	if value != nil && value != "" {
		if raw, err := phpser.MaybeSerialize(value); err == nil {
			where["meta_value"] = raw
		}
	}
	aff, err := r.wpdb.Delete(ctx, tbl, where)
	if err == nil && aff > 0 {
		r.notifyMutate("terms")
	}
	return aff > 0, err
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}
