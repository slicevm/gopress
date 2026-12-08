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
	Key     string `json:"key"`
	Value   string `json:"value"`
	Compare string `json:"compare"` // =, !=, >, >=, <, <=, LIKE, EXISTS
}

// TaxClause represents a single WP_Tax_Query condition.
type TaxClause struct {
	Taxonomy string   `json:"taxonomy"`
	Field    string   `json:"field"` // "slug" or "term_id"
	Terms    []string `json:"terms"`
}

// QueryArgs mirrors WP_Query constructor arguments.
type QueryArgs struct {
	PostType      []string          `json:"post_type"`
	PostStatus    []string          `json:"post_status"`
	P             int64             `json:"p"`
	PageID        int64             `json:"page_id"`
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
	OrderBy       string            `json:"orderby"` // date, ID, title, menu_order, modified
	Order         string            `json:"order"`   // ASC, DESC
	MetaQuery     []MetaClause      `json:"meta_query"`
	TaxQuery      []TaxClause       `json:"tax_query"`
	Feed          string            `json:"feed"`
	CustomVars    map[string]string `json:"custom_vars,omitempty"`
}

// PostTypeDef represents a registered WordPress post type (register_post_type).
type PostTypeDef struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Public      bool   `json:"public"`
	ShowInRest  bool   `json:"show_in_rest"`
	RestBase    string `json:"rest_base"`
	Hierarchical bool  `json:"hierarchical"`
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
