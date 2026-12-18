package rest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopress/gopress/internal/auth"
	"github.com/gopress/gopress/internal/content"
	"github.com/gopress/gopress/internal/options"
	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/rewrite"
)

// Request mirrors WP_REST_Request.
type Request struct {
	Method  string            `json:"method"`
	Route   string            `json:"route"`
	Params  map[string]string `json:"params"`
	Query   map[string]string `json:"query"`
	Body    map[string]any    `json:"body"`
	RawBody string            `json:"raw_body"`
	Headers map[string]string `json:"headers"`
	User    *auth.User        `json:"-"`
}

// Response mirrors WP_REST_Response.
type Response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []string          `json:"cookies,omitempty"`
	Data    any               `json:"data"`
}

// HandlerFunc processes a REST API request.
type HandlerFunc func(ctx context.Context, req *Request) (*Response, error)

// StreamHandlerFunc processes a raw streaming REST API request (e.g., SSE) after auth and CSRF nonce checks.
type StreamHandlerFunc func(ctx context.Context, w http.ResponseWriter, r *http.Request, req *Request)

// RouteEntry defines a registered REST route (built-in or plugin-registered via register_rest_route).
type RouteEntry struct {
	Namespace     string
	Pattern       string
	Regex         *regexp.Regexp
	Methods       []string
	Handler       HandlerFunc
	StreamHandler StreamHandlerFunc
}

// Server implements WordPress's WP_REST_Server (/wp-json/*).
type Server struct {
	mu      sync.RWMutex
	routes  []RouteEntry
	repo    *query.Repo
	opts    *options.Store
	authSvc *auth.Service
	siteURL string
}

// NewServer constructs a WP_REST_Server with built-in /wp/v2/* routes registered.
func NewServer(repo *query.Repo, opts *options.Store, authSvc *auth.Service, siteURL string) *Server {
	s := &Server{
		repo:    repo,
		opts:    opts,
		authSvc: authSvc,
		siteURL: strings.TrimRight(siteURL, "/"),
	}
	s.registerCoreV2Routes()
	return s
}

var phpNamedGroupRe = regexp.MustCompile(`\(\?<([A-Za-z_][A-Za-z0-9_]*)>`)

// RegisterRoute mimics WordPress's register_rest_route($namespace, $route, $args).
func (s *Server) RegisterRoute(namespace, route string, methods []string, fn HandlerFunc) error {
	ns := strings.Trim(namespace, "/")
	rt := "/" + strings.TrimLeft(route, "/")
	full := "/" + ns + rt
	if rt == "/" {
		full = "/" + ns
	}
	// Translate PHP PCRE named groups (?<name>...) -> Go RE2 (?P<name>...) and strip stray anchors
	pat := strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(full, "^"), "$"), "/")
	pat = phpNamedGroupRe.ReplaceAllString(pat, "(?P<$1>")
	// Anchor exact full match (accept optional trailing slash)
	re, err := regexp.Compile("^" + pat + "/?$")
	if err != nil {
		return fmt.Errorf("rest: invalid route pattern %q: %w", full, err)
	}
	if len(methods) == 0 {
		methods = []string{http.MethodGet}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes = append(s.routes, RouteEntry{
		Namespace: ns,
		Pattern:   full,
		Regex:     re,
		Methods:   methods,
		Handler:   fn,
	})
	return nil
}

// RegisterStreamRoute registers a streaming HTTP handler (e.g. Server-Sent Events) on the REST server.
func (s *Server) RegisterStreamRoute(namespace, route string, methods []string, fn StreamHandlerFunc) error {
	ns := strings.Trim(namespace, "/")
	rt := "/" + strings.TrimLeft(route, "/")
	full := "/" + ns + rt
	if rt == "/" {
		full = "/" + ns
	}
	pat := strings.TrimRight(strings.TrimSuffix(strings.TrimPrefix(full, "^"), "$"), "/")
	pat = phpNamedGroupRe.ReplaceAllString(pat, "(?P<$1>")
	re, err := regexp.Compile("^" + pat + "/?$")
	if err != nil {
		return fmt.Errorf("rest: invalid stream route pattern %q: %w", full, err)
	}
	if len(methods) == 0 {
		methods = []string{http.MethodPost}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes = append(s.routes, RouteEntry{
		Namespace:     ns,
		Pattern:       full,
		Regex:         re,
		Methods:       methods,
		StreamHandler: fn,
	})
	return nil
}

// Namespaces returns all unique registered REST namespaces.
func (s *Server) Namespaces() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, r := range s.routes {
		if !seen[r.Namespace] {
			seen[r.Namespace] = true
			out = append(out, r.Namespace)
		}
	}
	return out
}

// ServeREST dispatches an incoming HTTP request to the matching WordPress REST route.
func (s *Server) ServeREST(ctx context.Context, restRoute string, w http.ResponseWriter, r *http.Request, user *auth.User) {
	if restRoute == "" || restRoute == "/" {
		s.writeJSON(w, http.StatusOK, nil, s.buildDiscoveryIndex(ctx))
		return
	}

	// Canonical WordPress rest_cookie_check_errors(): if an authenticated cookie request presents
	// an X-WP-Nonce header or _wpnonce query arg, verify it against the authenticated user's ID
	// and fail closed with 403 rest_cookie_invalid_nonce when invalid or belonging to another user.
	if user != nil && s.authSvc != nil {
		if nonce := r.Header.Get("X-WP-Nonce"); nonce != "" {
			if s.authSvc.VerifyNonce(nonce, "wp_rest", user.ID, "", time.Now()) == 0 {
				s.writeJSON(w, http.StatusForbidden, nil, map[string]any{
					"code":    "rest_cookie_invalid_nonce",
					"message": "Cookie check failed",
					"data":    map[string]any{"status": 403},
				})
				return
			}
		} else if qn := r.URL.Query().Get("_wpnonce"); qn != "" {
			if s.authSvc.VerifyNonce(qn, "wp_rest", user.ID, "", time.Now()) == 0 {
				s.writeJSON(w, http.StatusForbidden, nil, map[string]any{
					"code":    "rest_cookie_invalid_nonce",
					"message": "Cookie check failed",
					"data":    map[string]any{"status": 403},
				})
				return
			}
		}
	}

	req := buildRequest(restRoute, r, user)

	s.mu.RLock()
	routes := make([]RouteEntry, len(s.routes))
	copy(routes, s.routes)
	s.mu.RUnlock()

	for _, entry := range routes {
		if !methodAllowed(r.Method, entry.Methods) {
			continue
		}
		m := entry.Regex.FindStringSubmatch(restRoute)
		if m == nil {
			continue
		}
		names := entry.Regex.SubexpNames()
		for i, name := range names {
			if i > 0 && name != "" && i < len(m) {
				req.Params[name] = m[i]
			}
		}
		if entry.StreamHandler != nil {
			entry.StreamHandler(ctx, w, r, req)
			return
		}
		resp, err := entry.Handler(ctx, req)
		if err != nil {
			s.writeJSON(w, http.StatusInternalServerError, nil, map[string]any{
				"code":    "rest_internal_error",
				"message": err.Error(),
				"data":    map[string]any{"status": 500},
			})
			return
		}
		status := resp.Status
		if status == 0 {
			status = http.StatusOK
		}
		for _, c := range resp.Cookies {
			if c != "" {
				w.Header().Add("Set-Cookie", c)
			}
		}
		s.writeJSON(w, status, resp.Headers, resp.Data)
		return
	}

	s.writeJSON(w, http.StatusNotFound, nil, map[string]any{
		"code":    "rest_no_route",
		"message": "No route was found matching the URL and request method.",
		"data":    map[string]any{"status": 404},
	})
}

// DispatchInternal executes a registered REST route directly inside Go without an HTTP loopback
// (powers WordPress's rest_do_request() and WP_REST_Server::dispatch() inside SliceVM).
func (s *Server) DispatchInternal(ctx context.Context, req *Request) (*Response, error) {
	if req == nil {
		return &Response{Status: 400, Data: map[string]any{"code": "rest_invalid_request", "message": "Empty REST request."}}, nil
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	route := "/" + strings.TrimLeft(strings.TrimSpace(req.Route), "/")
	if req.Params == nil {
		req.Params = map[string]string{}
	}
	if req.Query == nil {
		req.Query = map[string]string{}
	}
	if req.Body == nil {
		req.Body = map[string]any{}
	}
	if req.Headers == nil {
		req.Headers = map[string]string{}
	}

	s.mu.RLock()
	routes := make([]RouteEntry, len(s.routes))
	copy(routes, s.routes)
	s.mu.RUnlock()

	for _, entry := range routes {
		if !methodAllowed(method, entry.Methods) {
			continue
		}
		m := entry.Regex.FindStringSubmatch(route)
		if m == nil {
			continue
		}
		names := entry.Regex.SubexpNames()
		for i, name := range names {
			if i > 0 && name != "" && i < len(m) {
				req.Params[name] = m[i]
			}
		}
		if entry.Handler != nil {
			return entry.Handler(ctx, req)
		}
	}
	return &Response{
		Status: http.StatusNotFound,
		Data: map[string]any{
			"code":    "rest_no_route",
			"message": "No route was found matching the URL and request method.",
			"data":    map[string]any{"status": 404},
		},
	}, nil
}

func (s *Server) buildDiscoveryIndex(ctx context.Context) map[string]any {
	s.mu.RLock()
	routesMap := make(map[string]any, len(s.routes))
	for _, r := range s.routes {
		if existing, ok := routesMap[r.Pattern].(map[string]any); ok {
			prev, _ := existing["methods"].([]string)
			seen := make(map[string]bool, len(prev))
			for _, m := range prev {
				seen[m] = true
			}
			for _, m := range r.Methods {
				if !seen[m] {
					prev = append(prev, m)
					seen[m] = true
				}
			}
			existing["methods"] = prev
			continue
		}
		methodsCopy := append([]string{}, r.Methods...)
		routesMap[r.Pattern] = map[string]any{
			"namespace": r.Namespace,
			"methods":   methodsCopy,
		}
	}
	s.mu.RUnlock()

	return map[string]any{
		"name":        s.opts.GetString(ctx, "blogname", "GoPress"),
		"description": s.opts.GetString(ctx, "blogdescription", ""),
		"url":         s.siteURL,
		"home":        s.siteURL,
		"namespaces":  s.Namespaces(),
		"routes":      routesMap,
	}
}

func (s *Server) registerCoreV2Routes() {
	// GET /wp/v2/posts
	_ = s.RegisterRoute("wp/v2", "/posts", []string{"GET"}, func(ctx context.Context, req *Request) (*Response, error) {
		return s.handlePostsCollection(ctx, req, "post")
	})
	// POST /wp/v2/posts (WordPress canonical 401/403 capability check for unauthenticated writes)
	_ = s.RegisterRoute("wp/v2", "/posts", []string{"POST"}, func(_ context.Context, req *Request) (*Response, error) {
		if req.User == nil {
			return &Response{
				Status: http.StatusUnauthorized,
				Data: map[string]any{
					"code":    "rest_cannot_create",
					"message": "Sorry, you are not allowed to create posts as this user.",
					"data":    map[string]any{"status": http.StatusUnauthorized},
				},
			}, nil
		}
		if !req.User.Can("edit_posts") {
			return &Response{
				Status: http.StatusForbidden,
				Data: map[string]any{
					"code":    "rest_cannot_create",
					"message": "Sorry, you are not allowed to create posts as this user.",
					"data":    map[string]any{"status": http.StatusForbidden},
				},
			}, nil
		}
		return &Response{Status: http.StatusMethodNotAllowed, Data: map[string]any{"code": "rest_not_implemented"}}, nil
	})
	// GET /wp/v2/posts/(?P<id>\d+)
	_ = s.RegisterRoute("wp/v2", `/posts/(?P<id>\d+)`, []string{"GET"}, func(ctx context.Context, req *Request) (*Response, error) {
		return s.handleSinglePost(ctx, req, "post")
	})
	// GET /wp/v2/pages
	_ = s.RegisterRoute("wp/v2", "/pages", []string{"GET"}, func(ctx context.Context, req *Request) (*Response, error) {
		return s.handlePostsCollection(ctx, req, "page")
	})
	// GET /wp/v2/pages/(?P<id>\d+)
	_ = s.RegisterRoute("wp/v2", `/pages/(?P<id>\d+)`, []string{"GET"}, func(ctx context.Context, req *Request) (*Response, error) {
		return s.handleSinglePost(ctx, req, "page")
	})
	// GET /wp/v2/categories
	_ = s.RegisterRoute("wp/v2", "/categories", []string{"GET"}, func(ctx context.Context, _ *Request) (*Response, error) {
		return s.handleTerms(ctx, "category")
	})
	// GET /wp/v2/tags
	_ = s.RegisterRoute("wp/v2", "/tags", []string{"GET"}, func(ctx context.Context, _ *Request) (*Response, error) {
		return s.handleTerms(ctx, "post_tag")
	})
	// GET /wp/v2/comments
	_ = s.RegisterRoute("wp/v2", "/comments", []string{"GET"}, func(ctx context.Context, req *Request) (*Response, error) {
		postID, _ := strconv.ParseInt(req.Query["post"], 10, 64)
		comments, err := s.repo.GetComments(ctx, postID, true)
		if err != nil {
			return nil, err
		}
		items := make([]map[string]any, 0, len(comments))
		for _, c := range comments {
			items = append(items, map[string]any{
				"id":          c.CommentID,
				"post":        c.CommentPostID,
				"parent":      c.CommentParent,
				"author":      c.UserID,
				"author_name": c.CommentAuthor,
				"date":        strings.Replace(c.CommentDate, " ", "T", 1),
				"content":     map[string]any{"rendered": content.WPAutop(c.CommentContent)},
				"status":      "approved",
				"type":        c.CommentType,
			})
		}
		return &Response{Status: 200, Data: items}, nil
	})
	// GET /wp/v2/types
	_ = s.RegisterRoute("wp/v2", "/types", []string{"GET"}, func(_ context.Context, _ *Request) (*Response, error) {
		pts := s.repo.PostTypes()
		out := make(map[string]any)
		for name, def := range pts {
			if !def.ShowInRest {
				continue
			}
			out[name] = map[string]any{
				"name":         def.Label,
				"slug":         def.Name,
				"rest_base":    def.RestBase,
				"hierarchical": def.Hierarchical,
			}
		}
		return &Response{Status: 200, Data: out}, nil
	})
	// GET /wp/v2/taxonomies
	_ = s.RegisterRoute("wp/v2", "/taxonomies", []string{"GET"}, func(_ context.Context, _ *Request) (*Response, error) {
		txs := s.repo.Taxonomies()
		out := make(map[string]any)
		for name, def := range txs {
			if !def.ShowInRest {
				continue
			}
			out[name] = map[string]any{
				"name":         def.Label,
				"slug":         def.Name,
				"types":        def.ObjectTypes,
				"rest_base":    def.RestBase,
				"hierarchical": def.Hierarchical,
			}
		}
		return &Response{Status: 200, Data: out}, nil
	})
	// GET / POST / PUT / PATCH /wp/v2/users/me (standard WP Core REST endpoint used by @wordpress/core-data, Gutenberg, WooCommerce Admin, Elementor)
	serializeUser := func(u *auth.User) map[string]any {
		caps := u.Capabilities
		if caps == nil {
			caps = map[string]bool{}
		}
		roles := u.Roles
		if roles == nil {
			roles = []string{}
		}
		return map[string]any{
			"id":             u.ID,
			"name":           u.DisplayName,
			"username":       u.Login,
			"slug":           u.Nicename,
			"url":            u.URL,
			"email":          u.Email,
			"roles":          roles,
			"capabilities":   caps,
			"is_super_admin": u.Can("manage_options"),
			"meta":           map[string]any{},
			"avatar_urls": map[string]string{
				"24": "",
				"48": "",
				"96": "",
			},
		}
	}
	_ = s.RegisterRoute("wp/v2", "/users/me", []string{"GET", "POST", "PUT", "PATCH"}, func(_ context.Context, req *Request) (*Response, error) {
		if req.User == nil || req.User.ID == 0 {
			return &Response{Status: 401, Data: map[string]any{"code": "rest_not_logged_in", "message": "You are not currently logged in."}}, nil
		}
		return &Response{Status: 200, Data: serializeUser(req.User)}, nil
	})
	_ = s.RegisterRoute("wp/v2", "/users", []string{"GET"}, func(_ context.Context, req *Request) (*Response, error) {
		if req.User != nil && req.User.ID > 0 {
			return &Response{Status: 200, Data: []map[string]any{serializeUser(req.User)}}, nil
		}
		return &Response{Status: 200, Data: []map[string]any{}}, nil
	})
}

func (s *Server) handlePostsCollection(ctx context.Context, req *Request, postType string) (*Response, error) {
	perPage, _ := strconv.Atoi(req.Query["per_page"])
	if perPage <= 0 || perPage > 100 {
		perPage = 10
	}
	page, _ := strconv.Atoi(req.Query["page"])
	if page < 1 {
		page = 1
	}
	args := query.QueryArgs{
		PostType:     []string{postType},
		PostStatus:   []string{"publish"},
		Search:       req.Query["search"],
		Name:         req.Query["slug"],
		PostsPerPage: perPage,
		Paged:        page,
	}
	q, err := s.repo.Execute(ctx, args, nil, false)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(q.Posts))
	for _, p := range q.Posts {
		items = append(items, s.serializePost(ctx, p))
	}
	return &Response{
		Status: 200,
		Headers: map[string]string{
			"X-WP-Total":      strconv.Itoa(q.FoundPosts),
			"X-WP-TotalPages": strconv.Itoa(q.MaxNumPages),
		},
		Data: items,
	}, nil
}

func (s *Server) handleSinglePost(ctx context.Context, req *Request, postType string) (*Response, error) {
	id, _ := strconv.ParseInt(req.Params["id"], 10, 64)
	p, err := s.repo.GetPost(ctx, id)
	if err != nil {
		return nil, err
	}
	if p == nil || p.PostType != postType || p.PostStatus != "publish" {
		return &Response{
			Status: 404,
			Data: map[string]any{
				"code":    "rest_post_invalid_id",
				"message": "Invalid post ID.",
				"data":    map[string]any{"status": 404},
			},
		}, nil
	}
	return &Response{Status: 200, Data: s.serializePost(ctx, *p)}, nil
}

func (s *Server) handleTerms(ctx context.Context, taxonomy string) (*Response, error) {
	terms, err := s.repo.GetTerms(ctx, taxonomy)
	if err != nil {
		return nil, err
	}
	catBase := s.opts.GetString(ctx, "category_base", "")
	tagBase := s.opts.GetString(ctx, "tag_base", "")
	items := make([]map[string]any, 0, len(terms))
	for _, t := range terms {
		items = append(items, map[string]any{
			"id":          t.TermID,
			"count":       t.Count,
			"description": t.Description,
			"link":        rewrite.FormatTermLink(s.siteURL, taxonomy, t.Slug, catBase, tagBase),
			"name":        t.Name,
			"slug":        t.Slug,
			"taxonomy":    t.Taxonomy,
			"parent":      t.Parent,
		})
	}
	return &Response{Status: 200, Data: items}, nil
}

func (s *Server) serializePost(ctx context.Context, p query.Post) map[string]any {
	cats, _ := s.repo.GetObjectTerms(ctx, p.ID, "category")
	catIDs := make([]int64, 0, len(cats))
	primaryCat := ""
	for _, c := range cats {
		catIDs = append(catIDs, c.TermID)
		if primaryCat == "" {
			primaryCat = c.Slug
		}
	}
	tags, _ := s.repo.GetObjectTerms(ctx, p.ID, "post_tag")
	tagIDs := make([]int64, 0, len(tags))
	for _, tg := range tags {
		tagIDs = append(tagIDs, tg.TermID)
	}
	permStruct := s.opts.GetString(ctx, "permalink_structure", "/%year%/%monthnum%/%postname%/")
	link := rewrite.FormatPostPermalink(s.siteURL, permStruct, p, primaryCat, "")
	return map[string]any{
		"id":       p.ID,
		"date":     strings.Replace(p.PostDate, " ", "T", 1),
		"date_gmt": strings.Replace(p.PostDateGMT, " ", "T", 1),
		"guid":     map[string]any{"rendered": p.GUID},
		"modified": strings.Replace(p.PostModified, " ", "T", 1),
		"slug":     p.PostName,
		"status":   p.PostStatus,
		"type":     p.PostType,
		"link":     link,
		"title":    map[string]any{"rendered": p.PostTitle},
		"content":  map[string]any{"rendered": content.WPAutop(p.PostContent), "protected": false},
		"excerpt":  map[string]any{"rendered": content.WPAutop(p.PostExcerpt), "protected": false},
		"author":   p.PostAuthor,
		"categories": catIDs,
		"tags":       tagIDs,
	}
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, hdrs map[string]string, data any) {
	hasCT := false
	for k, v := range hdrs {
		if strings.EqualFold(k, "Content-Type") {
			hasCT = true
		}
		w.Header().Set(k, v)
	}
	if !hasCT {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func buildRequest(route string, r *http.Request, user *auth.User) *Request {
	q := make(map[string]string)
	for k, vals := range r.URL.Query() {
		if len(vals) > 0 {
			q[k] = vals[0]
		}
	}
	hdrs := make(map[string]string)
	for k, vals := range r.Header {
		if len(vals) > 0 {
			low := strings.ToLower(k)
			if low == "cookie" {
				hdrs[low] = strings.Join(vals, "; ")
			} else {
				hdrs[low] = strings.Join(vals, ", ")
			}
		}
	}

	bodyMap := make(map[string]any)
	var rawBody string
	if r.Body != nil {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "multipart/form-data") {
			if err := r.ParseMultipartForm(16 << 20); err == nil && r.MultipartForm != nil {
				for k, vals := range r.MultipartForm.Value {
					if len(vals) == 1 {
						bodyMap[k] = vals[0]
					} else if len(vals) > 1 {
						bodyMap[k] = vals
					}
				}
			}
		} else if strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			if err := r.ParseForm(); err == nil {
				for k, vals := range r.PostForm {
					if len(vals) == 1 {
						bodyMap[k] = vals[0]
					} else if len(vals) > 1 {
						bodyMap[k] = vals
					}
				}
			}
		} else {
			data, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			rawBody = string(data)
			if len(data) > 0 && strings.Contains(ct, "json") {
				_ = json.Unmarshal(data, &bodyMap)
			}
		}
	}

	return &Request{
		Method:  r.Method,
		Route:   route,
		Params:  make(map[string]string),
		Query:   q,
		Body:    bodyMap,
		RawBody: rawBody,
		Headers: hdrs,
		User:    user,
	}
}

func methodAllowed(method string, allowed []string) bool {
	for _, m := range allowed {
		if strings.EqualFold(m, method) || m == "ALL" {
			return true
		}
	}
	return false
}
