package query

import (
	"context"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/hooks"
	"github.com/gopress/gopress/internal/phpser"
)

// Repo manages posts, postmeta, terms, comments, and registered post types / taxonomies.
type Repo struct {
	wpdb      *db.WPDB
	mu        sync.RWMutex
	postTypes map[string]PostTypeDef
	taxos     map[string]TaxonomyDef
	onMutate  func(domain string)
}

// SetOnMutate registers a callback invoked after any post, postmeta, term, termmeta, or comment mutation.
func (r *Repo) SetOnMutate(fn func(domain string)) {
	r.mu.Lock()
	r.onMutate = fn
	r.mu.Unlock()
}

func (r *Repo) notifyMutate(domain string) {
	r.mu.RLock()
	fn := r.onMutate
	r.mu.RUnlock()
	if fn != nil {
		fn(domain)
	}
}

// NewRepo constructs a Repo initialized with WordPress's built-in post types and taxonomies.
func NewRepo(wpdb *db.WPDB) *Repo {
	r := &Repo{
		wpdb:      wpdb,
		postTypes: make(map[string]PostTypeDef),
		taxos:     make(map[string]TaxonomyDef),
	}
	r.registerDefaults()
	return r
}

func (r *Repo) registerDefaults() {
	defaults := []PostTypeDef{
		{Name: "post", Label: "Posts", Public: true, ShowInRest: true, RestBase: "posts"},
		{Name: "page", Label: "Pages", Public: true, ShowInRest: true, RestBase: "pages", Hierarchical: true},
		{Name: "attachment", Label: "Media", Public: true, ShowInRest: true, RestBase: "media"},
		{Name: "revision", Label: "Revisions", Public: false},
		{Name: "nav_menu_item", Label: "Navigation Menu Items", Public: false},
		{Name: "wp_block", Label: "Patterns", Public: false, ShowInRest: true, RestBase: "blocks"},
		{Name: "wp_template", Label: "Templates", Public: false, ShowInRest: true, RestBase: "templates"},
		{Name: "wp_navigation", Label: "Navigation", Public: false, ShowInRest: true, RestBase: "navigation"},
	}
	for _, pt := range defaults {
		r.postTypes[pt.Name] = pt
	}
	taxDefaults := []TaxonomyDef{
		{Name: "category", Label: "Categories", ObjectTypes: []string{"post"}, Public: true, ShowInRest: true, RestBase: "categories", Hierarchical: true},
		{Name: "post_tag", Label: "Tags", ObjectTypes: []string{"post"}, Public: true, ShowInRest: true, RestBase: "tags"},
		{Name: "nav_menu", Label: "Navigation Menus", ObjectTypes: []string{"nav_menu_item"}, Public: false},
	}
	for _, tx := range taxDefaults {
		r.taxos[tx.Name] = tx
	}
}

// RegisterPostType mimics register_post_type().
func (r *Repo) RegisterPostType(def PostTypeDef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if def.Label == "" {
		def.Label = def.Name
	}
	if def.RestBase == "" {
		def.RestBase = def.Name
	}
	if prev, ok := r.postTypes[def.Name]; ok && def.HasArchive == "" && prev.HasArchive != "" {
		def.HasArchive = prev.HasArchive
	}
	r.postTypes[def.Name] = def
}

// RegisterTaxonomy mimics register_taxonomy().
func (r *Repo) RegisterTaxonomy(def TaxonomyDef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if def.Label == "" {
		def.Label = def.Name
	}
	if def.RestBase == "" {
		def.RestBase = def.Name
	}
	r.taxos[def.Name] = def
}

// PostTypes returns all registered post types.
func (r *Repo) PostTypes() map[string]PostTypeDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]PostTypeDef, len(r.postTypes))
	for k, v := range r.postTypes {
		out[k] = v
	}
	return out
}

// Taxonomies returns all registered taxonomies.
func (r *Repo) Taxonomies() map[string]TaxonomyDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]TaxonomyDef, len(r.taxos))
	for k, v := range r.taxos {
		out[k] = v
	}
	return out
}

// GetPost mimics get_post($id).
func (r *Repo) GetPost(ctx context.Context, id int64) (*Post, error) {
	tbl := r.wpdb.MustTable("posts")
	row, err := r.wpdb.GetRow(ctx, "SELECT * FROM `"+tbl+"` WHERE ID = ? LIMIT 1", id)
	if err != nil || row == nil {
		return nil, err
	}
	p := rowToPost(row)
	return &p, nil
}

// GetPostByPath mimics get_page_by_path($path, OBJECT, $post_type).
func (r *Repo) GetPostByPath(ctx context.Context, slug, postType string) (*Post, error) {
	tbl := r.wpdb.MustTable("posts")
	if postType == "" {
		postType = "page"
	}
	row, err := r.wpdb.GetRow(ctx,
		"SELECT * FROM `"+tbl+"` WHERE post_name = ? AND post_type = ? AND post_status != 'trash' LIMIT 1",
		slug, postType)
	if err != nil || row == nil {
		return nil, err
	}
	p := rowToPost(row)
	return &p, nil
}

// InsertPost mimics wp_insert_post().
func (r *Repo) InsertPost(ctx context.Context, p Post) (int64, error) {
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	if p.PostDate == "" {
		p.PostDate = now
	}
	if p.PostDateGMT == "" {
		p.PostDateGMT = p.PostDate
	}
	if p.PostModified == "" {
		p.PostModified = p.PostDate
	}
	if p.PostStatus == "" {
		p.PostStatus = "publish"
	}
	if p.PostType == "" {
		p.PostType = "post"
	}
	if p.CommentStatus == "" {
		p.CommentStatus = "open"
	}
	if p.PingStatus == "" {
		p.PingStatus = "open"
	}
	tbl := r.wpdb.MustTable("posts")
	id, err := r.wpdb.Insert(ctx, tbl, map[string]any{
		"post_author":           p.PostAuthor,
		"post_date":             p.PostDate,
		"post_date_gmt":         p.PostDateGMT,
		"post_content":          p.PostContent,
		"post_title":            p.PostTitle,
		"post_excerpt":          p.PostExcerpt,
		"post_status":           p.PostStatus,
		"comment_status":        p.CommentStatus,
		"ping_status":           p.PingStatus,
		"post_password":         p.PostPassword,
		"post_name":             p.PostName,
		"to_ping":               "",
		"pinged":                "",
		"post_modified":         p.PostModified,
		"post_modified_gmt":     p.PostModified,
		"post_content_filtered": "",
		"post_parent":           p.PostParent,
		"guid":                  p.GUID,
		"menu_order":            p.MenuOrder,
		"post_type":             p.PostType,
		"post_mime_type":        p.PostMimeType,
		"comment_count":         p.CommentCount,
	})
	if err == nil {
		r.notifyMutate("posts")
	}
	return id, err
}

// GetPostMeta mimics get_post_meta($post_id, $key, $single).
func (r *Repo) GetPostMeta(ctx context.Context, postID int64, key string, single bool) (any, error) {
	tbl := r.wpdb.MustTable("postmeta")
	if key == "" {
		rows, err := r.wpdb.GetResults(ctx, "SELECT meta_key, meta_value FROM `"+tbl+"` WHERE post_id = ?", postID)
		if err != nil {
			return nil, err
		}
		all := make(map[string][]any)
		for _, row := range rows {
			k := fmt.Sprint(row["meta_key"])
			v := phpser.MaybeUnserialize(fmt.Sprint(row["meta_value"]))
			all[k] = append(all[k], v)
		}
		return all, nil
	}

	rows, err := r.wpdb.GetResults(ctx, "SELECT meta_value FROM `"+tbl+"` WHERE post_id = ? AND meta_key = ?", postID, key)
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

// UpdatePostMeta mimics update_post_meta($post_id, $key, $value).
func (r *Repo) UpdatePostMeta(ctx context.Context, postID int64, key string, value any) error {
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return err
	}
	tbl := r.wpdb.MustTable("postmeta")
	existing, err := r.wpdb.GetVar(ctx, "SELECT meta_id FROM `"+tbl+"` WHERE post_id = ? AND meta_key = ? LIMIT 1", postID, key)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err = r.wpdb.Insert(ctx, tbl, map[string]any{
			"post_id":    postID,
			"meta_key":   key,
			"meta_value": raw,
		})
		if err == nil && key != "_edit_lock" {
			r.notifyMutate("posts")
		}
		return err
	}
	aff, err := r.wpdb.Update(ctx, tbl, map[string]any{"meta_value": raw}, map[string]any{"post_id": postID, "meta_key": key})
	if err == nil && aff > 0 && key != "_edit_lock" {
		r.notifyMutate("posts")
	}
	return err
}

// GetTerms mimics get_terms(['taxonomy' => ...]).
func (r *Repo) GetTerms(ctx context.Context, taxonomy string) ([]Term, error) {
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	q := fmt.Sprintf(
		"SELECT t.term_id, tt.term_taxonomy_id, t.name, t.slug, tt.taxonomy, tt.description, tt.parent, tt.count "+
			"FROM `%s` t INNER JOIN `%s` tt ON t.term_id = tt.term_id WHERE tt.taxonomy = ? ORDER BY t.name ASC",
		tTerms, tTax,
	)
	rows, err := r.wpdb.GetResults(ctx, q, taxonomy)
	if err != nil {
		return nil, err
	}
	return rowsToTerms(rows), nil
}

// GetObjectTerms mimics wp_get_object_terms($post_id, $taxonomy).
func (r *Repo) GetObjectTerms(ctx context.Context, objectID int64, taxonomy string) ([]Term, error) {
	tTerms := r.wpdb.MustTable("terms")
	tTax := r.wpdb.MustTable("term_taxonomy")
	tRel := r.wpdb.MustTable("term_relationships")
	q := fmt.Sprintf(
		"SELECT t.term_id, tt.term_taxonomy_id, t.name, t.slug, tt.taxonomy, tt.description, tt.parent, tt.count "+
			"FROM `%s` t INNER JOIN `%s` tt ON t.term_id = tt.term_id "+
			"INNER JOIN `%s` tr ON tr.term_taxonomy_id = tt.term_taxonomy_id "+
			"WHERE tr.object_id = ? AND tt.taxonomy = ? ORDER BY tr.term_order ASC, t.name ASC",
		tTerms, tTax, tRel,
	)
	rows, err := r.wpdb.GetResults(ctx, q, objectID, taxonomy)
	if err != nil {
		return nil, err
	}
	return rowsToTerms(rows), nil
}

// GetComments mimics get_comments(['post_id' => ...]).
func (r *Repo) GetComments(ctx context.Context, postID int64, approvedOnly bool) ([]Comment, error) {
	tbl := r.wpdb.MustTable("comments")
	q := "SELECT * FROM `" + tbl + "` WHERE 1=1"
	var args []any
	if postID > 0 {
		q += " AND comment_post_ID = ?"
		args = append(args, postID)
	}
	if approvedOnly {
		q += " AND comment_approved = '1'"
	}
	q += " ORDER BY comment_date ASC"
	rows, err := r.wpdb.GetResults(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := make([]Comment, 0, len(rows))
	for _, row := range rows {
		out = append(out, Comment{
			CommentID:          asInt64(row["comment_ID"]),
			CommentPostID:      asInt64(row["comment_post_ID"]),
			CommentAuthor:      asStr(row["comment_author"]),
			CommentAuthorEmail: asStr(row["comment_author_email"]),
			CommentAuthorURL:   asStr(row["comment_author_url"]),
			CommentAuthorIP:    asStr(row["comment_author_IP"]),
			CommentDate:        asStr(row["comment_date"]),
			CommentContent:     asStr(row["comment_content"]),
			CommentApproved:    asStr(row["comment_approved"]),
			CommentType:        asStr(row["comment_type"]),
			CommentParent:      asInt64(row["comment_parent"]),
			UserID:             asInt64(row["user_id"]),
		})
	}
	return out, nil
}

// InsertComment mimics wp_insert_comment().
func (r *Repo) InsertComment(ctx context.Context, c Comment) (int64, error) {
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	if c.CommentDate == "" {
		c.CommentDate = now
	}
	if c.CommentApproved == "" {
		c.CommentApproved = "1"
	}
	if c.CommentType == "" {
		c.CommentType = "comment"
	}
	tbl := r.wpdb.MustTable("comments")
	id, err := r.wpdb.Insert(ctx, tbl, map[string]any{
		"comment_post_ID":      c.CommentPostID,
		"comment_author":       c.CommentAuthor,
		"comment_author_email": c.CommentAuthorEmail,
		"comment_author_url":   c.CommentAuthorURL,
		"comment_author_IP":    c.CommentAuthorIP,
		"comment_date":         c.CommentDate,
		"comment_date_gmt":     c.CommentDate,
		"comment_content":      c.CommentContent,
		"comment_approved":     c.CommentApproved,
		"comment_type":         c.CommentType,
		"comment_parent":       c.CommentParent,
		"user_id":              c.UserID,
	})
	if err == nil {
		r.notifyMutate("comments")
	}
	return id, err
}

// WPQuery implements WordPress's main/secondary WP_Query engine with The Loop state.
type WPQuery struct {
	Args        QueryArgs
	Posts       []Post
	PostCount   int
	FoundPosts  int
	MaxNumPages int
	CurrentIdx  int

	// Conditional tags mirroring WP_Query flags
	IsHome      bool
	IsFrontPage bool
	IsSingle    bool
	IsPage      bool
	IsSingular  bool
	IsArchive         bool
	IsPostTypeArchive bool
	ArchivePostType   string
	IsCategory        bool
	IsTag       bool
	IsAuthor    bool
	IsDate      bool
	IsSearch    bool
	Is404       bool
	IsFeed      bool
	IsMainQuery bool
	QueryVars   map[string]any
}

// Execute runs WP_Query against Repo, firing parse_query, pre_get_posts, and the_posts hooks.
func (r *Repo) Execute(ctx context.Context, args QueryArgs, h *hooks.Registry, isMain bool) (*WPQuery, error) {
	q := &WPQuery{
		Args:        args,
		CurrentIdx:  -1,
		IsMainQuery: isMain,
		QueryVars:   buildQueryVarsMap(args),
	}
	// Canonical WordPress WP_Query order: parse/classify query flags BEFORE firing parse_query and pre_get_posts
	// so plugins checking $q->is_post_type_archive() / $q->is_archive() / $q->is_page() see accurate flags.
	q.classifyFlags()

	if h != nil {
		if err := h.DoAction(ctx, "parse_query", q); err != nil {
			return nil, err
		}
		if err := h.DoAction(ctx, "pre_get_posts", q); err != nil {
			return nil, err
		}
	}

	q.classifyFlags()

	tPosts := r.wpdb.MustTable("posts")
	tMeta := r.wpdb.MustTable("postmeta")
	tRel := r.wpdb.MustTable("term_relationships")
	tTax := r.wpdb.MustTable("term_taxonomy")
	tTerms := r.wpdb.MustTable("terms")

	var joins []string
	var wheres []string
	var sqlArgs []any

	// Post type filter
	postTypes := q.Args.PostType
	if len(postTypes) == 0 {
		if q.Args.PageName != "" || q.Args.PageID > 0 {
			postTypes = []string{"page"}
		} else {
			postTypes = []string{"post"}
		}
	}
	if !(len(postTypes) == 1 && postTypes[0] == "any") {
		ph := make([]string, len(postTypes))
		for i, pt := range postTypes {
			ph[i] = "?"
			sqlArgs = append(sqlArgs, pt)
		}
		wheres = append(wheres, "p.post_type IN ("+strings.Join(ph, ",")+")")
	}

	// Post status filter
	statuses := q.Args.PostStatus
	if len(statuses) == 0 {
		statuses = []string{"publish"}
	}
	if !(len(statuses) == 1 && statuses[0] == "any") {
		ph := make([]string, len(statuses))
		for i, st := range statuses {
			ph[i] = "?"
			sqlArgs = append(sqlArgs, st)
		}
		wheres = append(wheres, "p.post_status IN ("+strings.Join(ph, ",")+")")
	}

	if q.Args.P > 0 {
		wheres = append(wheres, "p.ID = ?")
		sqlArgs = append(sqlArgs, q.Args.P)
	}
	if q.Args.PageID > 0 {
		wheres = append(wheres, "p.ID = ?")
		sqlArgs = append(sqlArgs, q.Args.PageID)
	}
	if len(q.Args.PostIn) > 0 {
		ph := make([]string, len(q.Args.PostIn))
		for i, id := range q.Args.PostIn {
			ph[i] = "?"
			sqlArgs = append(sqlArgs, id)
		}
		wheres = append(wheres, "p.ID IN ("+strings.Join(ph, ",")+")")
	}
	if len(q.Args.PostNotIn) > 0 {
		ph := make([]string, len(q.Args.PostNotIn))
		for i, id := range q.Args.PostNotIn {
			ph[i] = "?"
			sqlArgs = append(sqlArgs, id)
		}
		wheres = append(wheres, "p.ID NOT IN ("+strings.Join(ph, ",")+")")
	}
	if len(q.Args.PostNameIn) > 0 {
		ph := make([]string, len(q.Args.PostNameIn))
		for i, nm := range q.Args.PostNameIn {
			ph[i] = "?"
			sqlArgs = append(sqlArgs, nm)
		}
		wheres = append(wheres, "p.post_name IN ("+strings.Join(ph, ",")+")")
	}
	if q.Args.Name != "" {
		wheres = append(wheres, "p.post_name = ?")
		sqlArgs = append(sqlArgs, q.Args.Name)
	}
	if q.Args.PageName != "" {
		slug := q.Args.PageName
		if idx := strings.LastIndex(slug, "/"); idx >= 0 {
			slug = slug[idx+1:]
		}
		wheres = append(wheres, "p.post_name = ?")
		sqlArgs = append(sqlArgs, slug)
	}
	if q.Args.Author > 0 {
		wheres = append(wheres, "p.post_author = ?")
		sqlArgs = append(sqlArgs, q.Args.Author)
	}
	if q.Args.AuthorName != "" {
		tUsers := r.wpdb.MustTable("users")
		joins = append(joins, fmt.Sprintf("INNER JOIN `%s` u_auth ON u_auth.ID = p.post_author", tUsers))
		wheres = append(wheres, "u_auth.user_nicename = ?")
		sqlArgs = append(sqlArgs, q.Args.AuthorName)
	}
	if q.Args.PostParent != nil {
		wheres = append(wheres, "p.post_parent = ?")
		sqlArgs = append(sqlArgs, *q.Args.PostParent)
	}
	if q.Args.Search != "" {
		like := "%" + q.Args.Search + "%"
		wheres = append(wheres, "(p.post_title LIKE ? OR p.post_content LIKE ? OR p.post_excerpt LIKE ?)")
		sqlArgs = append(sqlArgs, like, like, like)
	}
	if q.Args.Year > 0 {
		wheres = append(wheres, "p.post_date LIKE ?")
		if q.Args.MonthNum > 0 && q.Args.Day > 0 {
			sqlArgs = append(sqlArgs, fmt.Sprintf("%04d-%02d-%02d%%", q.Args.Year, q.Args.MonthNum, q.Args.Day))
		} else if q.Args.MonthNum > 0 {
			sqlArgs = append(sqlArgs, fmt.Sprintf("%04d-%02d-%%", q.Args.Year, q.Args.MonthNum))
		} else {
			sqlArgs = append(sqlArgs, fmt.Sprintf("%04d-%%", q.Args.Year))
		}
	}

	// Category / Tag shortcuts + TaxQuery clauses (supports relation: AND/OR and operator: IN/NOT IN/AND/EXISTS/NOT EXISTS)
	taxClauses := append([]TaxClause{}, q.Args.TaxQuery...)
	if q.Args.CategoryName != "" {
		taxClauses = append(taxClauses, TaxClause{Taxonomy: "category", Field: "slug", Terms: []string{q.Args.CategoryName}})
	}
	if q.Args.Tag != "" {
		taxClauses = append(taxClauses, TaxClause{Taxonomy: "post_tag", Field: "slug", Terms: []string{q.Args.Tag}})
	}
	if len(taxClauses) > 0 {
		var taxExprs []string
		var taxArgs []any
		for _, tc := range taxClauses {
			if tc.Taxonomy == "" {
				continue
			}
			op := strings.ToUpper(strings.TrimSpace(tc.Operator))
			if op == "" {
				op = "IN"
			}
			col := "t.slug"
			isNumericField := false
			switch strings.ToLower(tc.Field) {
			case "term_id", "id":
				col = "t.term_id"
				isNumericField = true
			case "term_taxonomy_id":
				col = "tt.term_taxonomy_id"
				isNumericField = true
			case "name":
				col = "t.name"
			}
			cleanTerms := tc.Terms
			if isNumericField {
				cleanTerms = make([]string, 0, len(tc.Terms))
				for _, t := range tc.Terms {
					t = strings.TrimSpace(t)
					if n, err := strconv.ParseInt(t, 10, 64); err == nil && n > 0 {
						cleanTerms = append(cleanTerms, strconv.FormatInt(n, 10))
					}
				}
			}
			switch op {
			case "EXISTS":
				taxExprs = append(taxExprs, fmt.Sprintf(
					"EXISTS (SELECT 1 FROM `%s` tr INNER JOIN `%s` tt ON tr.term_taxonomy_id = tt.term_taxonomy_id WHERE tr.object_id = p.ID AND tt.taxonomy = ?)",
					tRel, tTax))
				taxArgs = append(taxArgs, tc.Taxonomy)
			case "NOT EXISTS":
				taxExprs = append(taxExprs, fmt.Sprintf(
					"NOT EXISTS (SELECT 1 FROM `%s` tr INNER JOIN `%s` tt ON tr.term_taxonomy_id = tt.term_taxonomy_id WHERE tr.object_id = p.ID AND tt.taxonomy = ?)",
					tRel, tTax))
				taxArgs = append(taxArgs, tc.Taxonomy)
			case "AND":
				var andParts []string
				for _, term := range cleanTerms {
					andParts = append(andParts, fmt.Sprintf(
						"EXISTS (SELECT 1 FROM `%s` tr INNER JOIN `%s` tt ON tr.term_taxonomy_id = tt.term_taxonomy_id INNER JOIN `%s` t ON t.term_id = tt.term_id WHERE tr.object_id = p.ID AND tt.taxonomy = ? AND %s = ?)",
						tRel, tTax, tTerms, col))
					taxArgs = append(taxArgs, tc.Taxonomy, term)
				}
				if len(andParts) > 0 {
					taxExprs = append(taxExprs, "("+strings.Join(andParts, " AND ")+")")
				}
			default: // IN or NOT IN
				if len(cleanTerms) == 0 {
					if op != "NOT IN" && len(tc.Terms) > 0 {
						taxExprs = append(taxExprs, "1=0")
					}
					continue
				}
				ph := make([]string, len(cleanTerms))
				taxArgs = append(taxArgs, tc.Taxonomy)
				for j, term := range cleanTerms {
					ph[j] = "?"
					taxArgs = append(taxArgs, term)
				}
				prefix := "EXISTS"
				if op == "NOT IN" {
					prefix = "NOT EXISTS"
				}
				taxExprs = append(taxExprs, fmt.Sprintf(
					"%s (SELECT 1 FROM `%s` tr INNER JOIN `%s` tt ON tr.term_taxonomy_id = tt.term_taxonomy_id INNER JOIN `%s` t ON t.term_id = tt.term_id WHERE tr.object_id = p.ID AND tt.taxonomy = ? AND %s IN (%s))",
					prefix, tRel, tTax, tTerms, col, strings.Join(ph, ",")))
			}
		}
		if len(taxExprs) > 0 {
			taxRel := " AND "
			if strings.EqualFold(q.Args.TaxRelation, "OR") {
				taxRel = " OR "
			}
			wheres = append(wheres, "("+strings.Join(taxExprs, taxRel)+")")
			sqlArgs = append(sqlArgs, taxArgs...)
		}
	}

	// Top-level meta_key / meta_value shorthand (AND'd independently of meta_query relation, matching WP_Query)
	if q.Args.MetaKey != "" {
		cmp := q.Args.MetaCompare
		if cmp == "" {
			if q.Args.MetaValue == "" {
				cmp = "EXISTS"
			} else {
				cmp = "="
			}
		}
		expr, cArgs := buildMetaSubquery(tMeta, MetaClause{
			Key:     q.Args.MetaKey,
			Value:   q.Args.MetaValue,
			Compare: cmp,
		})
		if expr != "" {
			wheres = append(wheres, expr)
			sqlArgs = append(sqlArgs, cArgs...)
		}
	}

	// MetaQuery clauses (supports relation: AND/OR, IN, NOT IN, BETWEEN, EXISTS, NOT EXISTS, NUMERIC)
	if len(q.Args.MetaQuery) > 0 {
		var metaExprs []string
		var metaArgs []any
		for _, mc := range q.Args.MetaQuery {
			if mc.Key == "" {
				continue
			}
			expr, cArgs := buildMetaSubquery(tMeta, mc)
			if expr != "" {
				metaExprs = append(metaExprs, expr)
				metaArgs = append(metaArgs, cArgs...)
			}
		}
		if len(metaExprs) > 0 {
			metaRel := " AND "
			if strings.EqualFold(q.Args.MetaRelation, "OR") {
				metaRel = " OR "
			}
			wheres = append(wheres, "("+strings.Join(metaExprs, metaRel)+")")
			sqlArgs = append(sqlArgs, metaArgs...)
		}
	}

	// Meta orderby support (meta_value / meta_value_num)
	obLower := strings.ToLower(strings.TrimSpace(q.Args.OrderBy))
	orderMetaKey := q.Args.MetaKey
	if orderMetaKey == "" && len(q.Args.MetaQuery) > 0 {
		orderMetaKey = q.Args.MetaQuery[0].Key
	}
	var joinArgs []any
	if (obLower == "meta_value" || obLower == "meta_value_num") && orderMetaKey != "" {
		joins = append(joins, fmt.Sprintf("LEFT JOIN `%s` pm_ord ON pm_ord.post_id = p.ID AND pm_ord.meta_key = ?", tMeta))
		joinArgs = append(joinArgs, orderMetaKey)
	}

	whereSQL := "1=1"
	if len(wheres) > 0 {
		whereSQL = strings.Join(wheres, " AND ")
	}
	joinSQL := strings.Join(joins, " ")
	allWhereArgs := append(joinArgs, sqlArgs...)

	// Count total matching posts (skipped when no_found_rows is true)
	if !q.Args.NoFoundRows {
		countQ := fmt.Sprintf("SELECT COUNT(DISTINCT p.ID) FROM `%s` p %s WHERE %s", tPosts, joinSQL, whereSQL)
		cntRaw, err := r.wpdb.GetVar(ctx, countQ, allWhereArgs...)
		if err != nil {
			return nil, err
		}
		q.FoundPosts = int(asInt64(cntRaw))
	}

	// Ordering (strict column allowlist; supports space-separated multi-column orderby like "menu_order title")
	orderDir := "DESC"
	if strings.EqualFold(q.Args.Order, "ASC") {
		orderDir = "ASC"
	}
	orderClause := buildOrderByClause(q.Args.OrderBy, orderDir, orderMetaKey)

	perPage := q.Args.PostsPerPage
	if perPage == 0 {
		perPage = 10
	}
	paged := q.Args.Paged
	if paged < 1 {
		paged = 1
	}

	limitSQL := ""
	queryArgs := append([]any{}, allWhereArgs...)
	if perPage > 0 {
		offset := (paged - 1) * perPage
		if q.Args.Offset > 0 {
			offset = q.Args.Offset
		}
		limitSQL = " LIMIT ? OFFSET ?"
		queryArgs = append(queryArgs, perPage, offset)
		if !q.Args.NoFoundRows {
			q.MaxNumPages = (q.FoundPosts + perPage - 1) / perPage
		} else {
			q.MaxNumPages = 1
		}
	} else {
		q.MaxNumPages = 1
	}

	selectQ := fmt.Sprintf("SELECT DISTINCT p.* FROM `%s` p %s WHERE %s%s%s",
		tPosts, joinSQL, whereSQL, orderClause, limitSQL)
	rows, err := r.wpdb.GetResults(ctx, selectQ, queryArgs...)
	if err != nil {
		return nil, err
	}
	q.Posts = make([]Post, 0, len(rows))
	for _, row := range rows {
		q.Posts = append(q.Posts, rowToPost(row))
	}

	// Special cross-driver ordering modes: post__in exact sequence & rand shuffle
	if obLower == "post__in" && len(q.Args.PostIn) > 0 && len(q.Posts) > 1 {
		byID := make(map[int64]Post, len(q.Posts))
		for _, p := range q.Posts {
			byID[p.ID] = p
		}
		ordered := make([]Post, 0, len(q.Posts))
		for _, id := range q.Args.PostIn {
			if p, ok := byID[id]; ok {
				ordered = append(ordered, p)
			}
		}
		q.Posts = ordered
	} else if obLower == "rand" && len(q.Posts) > 1 {
		rand.Shuffle(len(q.Posts), func(i, j int) { q.Posts[i], q.Posts[j] = q.Posts[j], q.Posts[i] })
	}

	q.PostCount = len(q.Posts)
	if q.Args.NoFoundRows {
		q.FoundPosts = q.PostCount
	}

	if h != nil {
		filtered, err := h.ApplyFilters(ctx, "the_posts", q.Posts, q)
		if err != nil {
			return nil, err
		}
		if ps, ok := filtered.([]Post); ok {
			q.Posts = ps
			q.PostCount = len(ps)
		}
	}

	// Ambiguous single-segment slug (e.g. /%postname%/): check page first, then fall back to post.
	if q.PostCount == 0 && q.Args.AmbiguousSlug && q.Args.PageName != "" && len(q.Args.PostType) == 0 {
		fallbackArgs := q.Args
		fallbackArgs.AmbiguousSlug = false
		fallbackArgs.Name = fallbackArgs.PageName
		fallbackArgs.PageName = ""
		fallbackArgs.PostType = []string{"post"}
		if fq, err := r.Execute(ctx, fallbackArgs, h, isMain); err == nil && fq.PostCount > 0 {
			return fq, nil
		}
	}

	if q.PostCount == 0 && (q.IsSingle || q.IsPage || q.IsCategory || q.IsTag || q.IsAuthor) {
		q.Is404 = true
		q.IsSingle = false
		q.IsPage = false
		q.IsSingular = false
	}
	return q, nil
}

func buildQueryVarsMap(args QueryArgs) map[string]any {
	m := map[string]any{}
	if args.P > 0 {
		m["p"] = args.P
	}
	if args.PageID > 0 {
		m["page_id"] = args.PageID
	}
	if args.Name != "" {
		m["name"] = args.Name
	}
	if args.PageName != "" {
		m["pagename"] = args.PageName
	}
	if args.CategoryName != "" {
		m["category_name"] = args.CategoryName
	}
	if args.Tag != "" {
		m["tag"] = args.Tag
	}
	if args.Author > 0 {
		m["author"] = args.Author
	}
	if args.AuthorName != "" {
		m["author_name"] = args.AuthorName
	}
	if args.Search != "" {
		m["s"] = args.Search
	}
	if args.Year > 0 {
		m["year"] = args.Year
	}
	if args.MonthNum > 0 {
		m["monthnum"] = args.MonthNum
	}
	if args.Day > 0 {
		m["day"] = args.Day
	}
	if args.Paged > 1 {
		m["paged"] = args.Paged
	} else {
		m["paged"] = 0
	}
	if args.PostsPerPage > 0 {
		m["posts_per_page"] = args.PostsPerPage
	} else {
		m["posts_per_page"] = 10
	}
	if args.Feed != "" {
		m["feed"] = args.Feed
	}
	if len(args.PostType) == 1 {
		m["post_type"] = args.PostType[0]
	} else if len(args.PostType) > 1 {
		m["post_type"] = args.PostType
	}
	for k, v := range args.CustomVars {
		m[k] = v
	}
	return m
}

func (q *WPQuery) classifyFlags() {
	if q.Args.Feed != "" {
		q.IsFeed = true
	}
	switch {
	case q.Args.Search != "":
		q.IsSearch = true
	case q.Args.P > 0 || q.Args.Name != "":
		q.IsSingle = true
		q.IsSingular = true
	case q.Args.PageID > 0 || q.Args.PageName != "":
		q.IsPage = true
		q.IsSingular = true
	case q.Args.CategoryName != "":
		q.IsCategory = true
		q.IsArchive = true
	case q.Args.Tag != "":
		q.IsTag = true
		q.IsArchive = true
	case q.Args.Author > 0 || q.Args.AuthorName != "":
		q.IsAuthor = true
		q.IsArchive = true
	case q.Args.Year > 0:
		q.IsDate = true
		q.IsArchive = true
	case len(q.Args.PostType) == 1 && q.Args.PostType[0] != "" && q.Args.PostType[0] != "post" && q.Args.PostType[0] != "page" && q.Args.PostType[0] != "any":
		q.IsArchive = true
		q.IsPostTypeArchive = true
		q.ArchivePostType = q.Args.PostType[0]
		q.IsHome = false
		q.IsFrontPage = false
	default:
		q.IsHome = true
		q.IsFrontPage = true
	}
}

// HavePosts mimics WP_Query::have_posts().
func (q *WPQuery) HavePosts() bool {
	return q.CurrentIdx+1 < len(q.Posts)
}

// ThePost advances The Loop cursor and returns the current Post.
func (q *WPQuery) ThePost() *Post {
	if q.CurrentIdx+1 >= len(q.Posts) {
		return nil
	}
	q.CurrentIdx++
	return &q.Posts[q.CurrentIdx]
}

// CurrentPost returns the current Post in The Loop (or first post if not started).
func (q *WPQuery) CurrentPost() *Post {
	if q.CurrentIdx >= 0 && q.CurrentIdx < len(q.Posts) {
		return &q.Posts[q.CurrentIdx]
	}
	if len(q.Posts) > 0 {
		return &q.Posts[0]
	}
	return nil
}

// RewindPosts resets The Loop cursor.
func (q *WPQuery) RewindPosts() { q.CurrentIdx = -1 }

func safeOrderByToken(ob, orderMetaKey string) string {
	switch strings.ToLower(strings.TrimSpace(ob)) {
	case "id":
		return "p.ID"
	case "title":
		return "p.post_title"
	case "name":
		return "p.post_name"
	case "menu_order":
		return "p.menu_order"
	case "modified":
		return "p.post_modified"
	case "parent":
		return "p.post_parent"
	case "comment_count":
		return "p.comment_count"
	case "type":
		return "p.post_type"
	case "author":
		return "p.post_author"
	case "meta_value":
		if orderMetaKey != "" {
			return "pm_ord.meta_value"
		}
		return "p.post_date"
	case "meta_value_num":
		if orderMetaKey != "" {
			return "CAST(pm_ord.meta_value AS SIGNED)"
		}
		return "p.post_date"
	case "date":
		return "p.post_date"
	default:
		return "p.post_date"
	}
}

func buildOrderByClause(rawOrderBy, defaultDir, orderMetaKey string) string {
	trimmed := strings.TrimSpace(rawOrderBy)
	if strings.EqualFold(trimmed, "none") {
		return ""
	}
	if trimmed == "" {
		return " ORDER BY p.post_date " + defaultDir
	}
	tokens := strings.Fields(trimmed)
	parts := make([]string, 0, len(tokens))
	seen := make(map[string]bool)
	for _, tok := range tokens {
		col := safeOrderByToken(tok, orderMetaKey)
		if !seen[col] {
			seen[col] = true
			parts = append(parts, col+" "+defaultDir)
		}
	}
	if len(parts) == 0 {
		return " ORDER BY p.post_date " + defaultDir
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}

func safeMetaCompare(c string) string {
	switch strings.ToUpper(strings.TrimSpace(c)) {
	case "!=", "<>", ">", ">=", "<", "<=", "LIKE", "NOT LIKE", "EXISTS":
		return strings.ToUpper(strings.TrimSpace(c))
	default:
		return "="
	}
}

func rowToPost(row map[string]any) Post {
	return Post{
		ID:            asInt64(row["ID"]),
		PostAuthor:    asInt64(row["post_author"]),
		PostDate:      asStr(row["post_date"]),
		PostDateGMT:   asStr(row["post_date_gmt"]),
		PostContent:   asStr(row["post_content"]),
		PostTitle:     asStr(row["post_title"]),
		PostExcerpt:   asStr(row["post_excerpt"]),
		PostStatus:    asStr(row["post_status"]),
		CommentStatus: asStr(row["comment_status"]),
		PingStatus:    asStr(row["ping_status"]),
		PostPassword:  asStr(row["post_password"]),
		PostName:      asStr(row["post_name"]),
		PostModified:  asStr(row["post_modified"]),
		PostParent:    asInt64(row["post_parent"]),
		GUID:          asStr(row["guid"]),
		MenuOrder:     int(asInt64(row["menu_order"])),
		PostType:      asStr(row["post_type"]),
		PostMimeType:  asStr(row["post_mime_type"]),
		CommentCount:  asInt64(row["comment_count"]),
	}
}

func rowsToTerms(rows []map[string]any) []Term {
	out := make([]Term, 0, len(rows))
	for _, row := range rows {
		out = append(out, Term{
			TermID:         asInt64(row["term_id"]),
			TermTaxonomyID: asInt64(row["term_taxonomy_id"]),
			Name:           asStr(row["name"]),
			Slug:           asStr(row["slug"]),
			Taxonomy:       asStr(row["taxonomy"]),
			Description:    asStr(row["description"]),
			Parent:         asInt64(row["parent"]),
			Count:          asInt64(row["count"]),
		})
	}
	return out
}

func asInt64(v any) int64 {
	if v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	default:
		n, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return n
	}
}

func asStr(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
