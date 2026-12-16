package query

// Post mirrors WordPress's WP_Post object.
type Post struct {
	ID            int64  `json:"ID"`
	PostAuthor    int64  `json:"post_author"`
	PostDate      string `json:"post_date"`
	PostDateGMT   string `json:"post_date_gmt"`
	PostContent   string `json:"post_content"`
	PostTitle     string `json:"post_title"`
	PostExcerpt   string `json:"post_excerpt"`
	PostStatus    string `json:"post_status"`
	CommentStatus string `json:"comment_status"`
	PingStatus    string `json:"ping_status"`
	PostPassword  string `json:"post_password"`
	PostName      string `json:"post_name"`
	PostModified  string `json:"post_modified"`
	PostParent    int64  `json:"post_parent"`
	GUID          string `json:"guid"`
	MenuOrder     int    `json:"menu_order"`
	PostType      string `json:"post_type"`
	PostMimeType  string `json:"post_mime_type"`
	CommentCount  int64  `json:"comment_count"`
}

// Term mirrors WordPress's WP_Term object.
type Term struct {
	TermID         int64  `json:"term_id"`
	TermTaxonomyID int64  `json:"term_taxonomy_id"`
	Name           string `json:"name"`
	Slug           string `json:"slug"`
	Taxonomy       string `json:"taxonomy"`
	Description    string `json:"description"`
	Parent         int64  `json:"parent"`
	Count          int64  `json:"count"`
}

// Comment mirrors WordPress's WP_Comment object.
type Comment struct {
	CommentID          int64  `json:"comment_ID"`
	CommentPostID      int64  `json:"comment_post_ID"`
	CommentAuthor      string `json:"comment_author"`
	CommentAuthorEmail string `json:"comment_author_email"`
	CommentAuthorURL   string `json:"comment_author_url"`
	CommentAuthorIP    string `json:"comment_author_IP"`
	CommentDate        string `json:"comment_date"`
	CommentContent     string `json:"comment_content"`
	CommentApproved    string `json:"comment_approved"`
	CommentType        string `json:"comment_type"`
	CommentParent      int64  `json:"comment_parent"`
	UserID             int64  `json:"user_id"`
}

// MetaClause represents a single WP_Meta_Query condition.
type MetaClause struct {
	Key     string   `json:"key"`
	Value   string   `json:"value"`
	Values  []string `json:"values,omitempty"`  // For IN, NOT IN, BETWEEN, NOT BETWEEN
	Compare string   `json:"compare"`           // =, !=, >, >=, <, <=, LIKE, NOT LIKE, IN, NOT IN, BETWEEN, NOT BETWEEN, EXISTS, NOT EXISTS
	Type    string   `json:"type,omitempty"`    // CHAR, NUMERIC, SIGNED, UNSIGNED, DECIMAL, DATE, DATETIME
}

// TaxClause represents a single WP_Tax_Query condition.
type TaxClause struct {
	Taxonomy string   `json:"taxonomy"`
	Field    string   `json:"field"`              // "slug", "term_id", or "name"
	Terms    []string `json:"terms"`
	Operator string   `json:"operator,omitempty"` // IN (default), NOT IN, AND, EXISTS, NOT EXISTS
}

// QueryArgs mirrors WP_Query constructor arguments.
type QueryArgs struct {
	PostType      []string          `json:"post_type"`
	PostStatus    []string          `json:"post_status"`
	P             int64             `json:"p"`
	PageID        int64             `json:"page_id"`
	PostIn        []int64           `json:"post__in,omitempty"`
	PostNotIn     []int64           `json:"post__not_in,omitempty"`
	PostNameIn    []string          `json:"post_name__in,omitempty"`
	Name          string            `json:"name"`
	PageName      string            `json:"pagename"`
	AmbiguousSlug bool              `json:"ambiguous_slug,omitempty"`
	CategoryName  string            `json:"category_name"`
	Tag           string            `json:"tag"`
	Author        int64             `json:"author"`
	AuthorName    string            `json:"author_name"`
	Search        string            `json:"s"`
	Year          int               `json:"year"`
	MonthNum      int               `json:"monthnum"`
	Day           int               `json:"day"`
	PostParent    *int64            `json:"post_parent"`
	PostsPerPage  int               `json:"posts_per_page"`
	Paged         int               `json:"paged"`
	Offset        int               `json:"offset,omitempty"`
	Fields        string            `json:"fields,omitempty"` // "", "ids", "id=>parent"
	NoFoundRows   bool              `json:"no_found_rows,omitempty"`
	OrderBy       string            `json:"orderby"` // date, ID, title, name, menu_order, modified, post__in, meta_value, meta_value_num, rand
	Order         string            `json:"order"`   // ASC, DESC
	MetaKey       string            `json:"meta_key,omitempty"`
	MetaValue     string            `json:"meta_value,omitempty"`
	MetaCompare   string            `json:"meta_compare,omitempty"`
	MetaRelation  string            `json:"meta_relation,omitempty"` // AND (default) or OR
	MetaQuery     []MetaClause      `json:"meta_query"`
	TaxRelation   string            `json:"tax_relation,omitempty"` // AND (default) or OR
	TaxQuery      []TaxClause       `json:"tax_query"`
	Feed          string            `json:"feed"`
	CustomVars    map[string]string `json:"custom_vars,omitempty"`
}

// PostTypeDef represents a registered WordPress post type (register_post_type).
type PostTypeDef struct {
	Name         string  `json:"name"`
	Label        string  `json:"label"`
	SingularName string  `json:"singular_name,omitempty"`
	Public       bool    `json:"public"`
	ShowUI       bool    `json:"show_ui,omitempty"`
	ShowInMenu   bool    `json:"show_in_menu,omitempty"`
	MenuParent   string  `json:"menu_parent,omitempty"`
	MenuIcon     string  `json:"menu_icon,omitempty"`
	MenuPosition float64 `json:"menu_position,omitempty"`
	RewriteSlug  string  `json:"rewrite_slug,omitempty"`
	HasArchive   string  `json:"has_archive,omitempty"`
	ShowInRest   bool    `json:"show_in_rest"`
	RestBase     string  `json:"rest_base"`
	Hierarchical bool    `json:"hierarchical"`
}

// TaxonomyDef represents a registered WordPress taxonomy (register_taxonomy).
type TaxonomyDef struct {
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	ObjectTypes  []string `json:"object_types"`
	Public       bool     `json:"public"`
	ShowInRest   bool     `json:"show_in_rest"`
	RestBase     string   `json:"rest_base"`
	Hierarchical bool     `json:"hierarchical"`
}
