package rewrite

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/gopress/gopress/internal/query"
)

// WordPress EP_* endpoint bitmasks (wp-includes/rewrite.php).
const (
	EPNone        = 0
	EPPermalink   = 1
	EPAttachment  = 2
	EPDate        = 4
	EPYear        = 8
	EPMonth       = 16
	EPDay         = 32
	EPRoot        = 64
	EPComments    = 128
	EPSearch      = 256
	EPCategories  = 512
	EPTags        = 1024
	EPAuthors     = 2048
	EPPages       = 4096
	EPAllArchives = EPDate | EPYear | EPMonth | EPDay | EPCategories | EPTags | EPAuthors
	EPAll         = EPPermalink | EPAttachment | EPRoot | EPComments | EPSearch | EPPages | EPAllArchives
)

// MatchResult describes how a WordPress request URL was parsed.
type MatchResult struct {
	Kind      string          // "front", "rest", "admin", "login", "ajax", "feed"
	RestRoute string          // When Kind == "rest" (e.g. "/wp/v2/posts")
	QueryArgs query.QueryArgs // Parsed WP_Query arguments
}

// RewriteRule represents a custom rule registered via add_rewrite_rule().
type RewriteRule struct {
	Regex    string
	Query    string
	compiled *regexp.Regexp
}

// RewriteTag represents a permalink structure tag registered via add_rewrite_tag().
type RewriteTag struct {
	Tag   string // e.g. "%product%"
	Regex string // e.g. "([^/]+)"
	Query string // e.g. "product="
}

// RewriteEndpoint represents an endpoint registered via add_rewrite_endpoint().
type RewriteEndpoint struct {
	Name     string
	Places   int
	QueryVar string
}

type compiledPermastruct struct {
	raw        string
	re         *regexp.Regexp
	tagOrder   []string // tag names matching submatch groups 1..N
	isBareSlug bool     // true for "/%postname%/" or "/%postname%"
}

// Router mirrors WordPress's WP_Rewrite: compiles custom permalink_structure,
// category_base, tag_base, custom rewrite rules (top/bottom), tags, and endpoints.
type Router struct {
	mu                 sync.RWMutex
	permalinkStructure string
	categoryBase       string
	tagBase            string
	authorBase         string
	topRules           []RewriteRule
	bottomRules        []RewriteRule
	tags               map[string]RewriteTag
	endpoints          []RewriteEndpoint
	compiled           *compiledPermastruct
}

var (
	yearRe      = regexp.MustCompile(`^(\d{4})$`)
	yearMonRe   = regexp.MustCompile(`^(\d{4})/(\d{2})$`)
	yearMonDay  = regexp.MustCompile(`^(\d{4})/(\d{2})/(\d{2})$`)
	pagedRe     = regexp.MustCompile(`^(.*?)/?page/(\d+)$`)
	tagTokenRe  = regexp.MustCompile(`%[a-zA-Z0-9_-]+%`)
	matchesRef  = regexp.MustCompile(`\$matches\[(\d+)\]`)
	defaultRtr  = NewRouter("/%year%/%monthnum%/%postname%/", "category", "tag")
)

func builtinTags() map[string]RewriteTag {
	return map[string]RewriteTag{
		"%year%":     {Tag: "%year%", Regex: `([0-9]{4})`, Query: "year="},
		"%monthnum%": {Tag: "%monthnum%", Regex: `([0-9]{1,2})`, Query: "monthnum="},
		"%day%":      {Tag: "%day%", Regex: `([0-9]{1,2})`, Query: "day="},
		"%hour%":     {Tag: "%hour%", Regex: `([0-9]{1,2})`, Query: "hour="},
		"%minute%":   {Tag: "%minute%", Regex: `([0-9]{1,2})`, Query: "minute="},
		"%second%":   {Tag: "%second%", Regex: `([0-9]{1,2})`, Query: "second="},
		"%postname%": {Tag: "%postname%", Regex: `([^/]+)`, Query: "name="},
		"%post_id%":  {Tag: "%post_id%", Regex: `([0-9]+)`, Query: "p="},
		"%category%": {Tag: "%category%", Regex: `(.+?)`, Query: "category_name="},
		"%author%":   {Tag: "%author%", Regex: `([^/]+)`, Query: "author_name="},
	}
}

// NewRouter creates a WP_Rewrite-compatible router initialized with the given permalink settings.
func NewRouter(permalinkStructure, categoryBase, tagBase string) *Router {
	r := &Router{
		authorBase: "author",
		tags:       builtinTags(),
	}
	r.SetConfig(permalinkStructure, categoryBase, tagBase)
	return r
}

// SetConfig updates permalink_structure, category_base, and tag_base and recompiles patterns.
func (r *Router) SetConfig(permalinkStructure, categoryBase, tagBase string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.permalinkStructure = strings.TrimSpace(permalinkStructure)
	cb := strings.Trim(strings.TrimSpace(categoryBase), "/")
	if cb == "" {
		cb = "category"
	}
	tb := strings.Trim(strings.TrimSpace(tagBase), "/")
	if tb == "" {
		tb = "tag"
	}
	r.categoryBase = cb
	r.tagBase = tb
	r.compiled = r.compilePermastructLocked(r.permalinkStructure)
}

// PermalinkStructure returns the active permalink_structure option.
func (r *Router) PermalinkStructure() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.permalinkStructure
}

// CategoryBase returns the active category URL prefix (default "category").
func (r *Router) CategoryBase() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.categoryBase
}

// TagBase returns the active tag URL prefix (default "tag").
func (r *Router) TagBase() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tagBase
}

// UsingPermalinks mimics WP_Rewrite::using_permalinks().
func (r *Router) UsingPermalinks() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.permalinkStructure != ""
}

// AddRule mimics add_rewrite_rule($regex, $query, $after).
func (r *Router) AddRule(regexStr, queryStr, after string) error {
	norm := strings.TrimPrefix(regexStr, "/")
	re, err := regexp.Compile(norm)
	if err != nil {
		return err
	}
	rule := RewriteRule{Regex: regexStr, Query: queryStr, compiled: re}
	r.mu.Lock()
	defer r.mu.Unlock()
	upsert := func(list []RewriteRule) []RewriteRule {
		for i := range list {
			if list[i].Regex == regexStr {
				list[i] = rule
				return list
			}
		}
		return append(list, rule)
	}
	if strings.EqualFold(after, "top") {
		r.topRules = upsert(r.topRules)
	} else {
		r.bottomRules = upsert(r.bottomRules)
	}
	return nil
}

// AddTag mimics add_rewrite_tag($tag, $regex, $query).
func (r *Router) AddTag(tag, regexStr, queryStr string) {
	if tag == "" {
		return
	}
	if !strings.HasPrefix(tag, "%") {
		tag = "%" + tag + "%"
	}
	if queryStr == "" {
		queryStr = strings.Trim(tag, "%") + "="
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tags[tag] = RewriteTag{Tag: tag, Regex: regexStr, Query: queryStr}
	r.compiled = r.compilePermastructLocked(r.permalinkStructure)
}

// AddEndpoint mimics add_rewrite_endpoint($name, $places, $query_var).
func (r *Router) AddEndpoint(name string, places int, queryVar string) {
	name = strings.Trim(name, "/")
	if name == "" {
		return
	}
	if queryVar == "" {
		queryVar = name
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.endpoints {
		if r.endpoints[i].Name == name {
			r.endpoints[i] = RewriteEndpoint{Name: name, Places: places, QueryVar: queryVar}
			return
		}
	}
	r.endpoints = append(r.endpoints, RewriteEndpoint{Name: name, Places: places, QueryVar: queryVar})
}

// Rules returns the compiled WordPress rewrite_rules map (regex -> index.php?...) suitable for wp_options.
func (r *Router) Rules() map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]string)
	for _, rule := range r.topRules {
		out[rule.Regex] = rule.Query
	}
	out[r.categoryBase+"/(.+?)/?$"] = "index.php?category_name=$matches[1]"
	out[r.tagBase+"/([^/]+)/?$"] = "index.php?tag=$matches[1]"
	out[r.authorBase+"/([^/]+)/?$"] = "index.php?author_name=$matches[1]"
	if r.compiled != nil && r.compiled.re != nil {
		var qs []string
		for i, t := range r.compiled.tagOrder {
			if def, ok := r.tags[t]; ok {
				qs = append(qs, fmt.Sprintf("%s$matches[%d]", def.Query, i+1))
			}
		}
		out[r.compiled.re.String()] = "index.php?" + strings.Join(qs, "&")
	}
	for _, rule := range r.bottomRules {
		out[rule.Regex] = rule.Query
	}
	return out
}

func (r *Router) compilePermastructLocked(structure string) *compiledPermastruct {
	trimmed := strings.Trim(structure, "/")
	// Strip leading index.php/ if present (PATHINFO permalinks)
	trimmed = strings.TrimPrefix(trimmed, "index.php/")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return nil
	}
	if trimmed == "%postname%" {
		return &compiledPermastruct{
			raw:        structure,
			re:         regexp.MustCompile(`^([^/]+)$`),
			tagOrder:   []string{"%postname%"},
			isBareSlug: true,
		}
	}

	var pattern strings.Builder
	pattern.WriteString("^")
	var tagOrder []string
	locs := tagTokenRe.FindAllStringIndex(trimmed, -1)
	last := 0
	for _, loc := range locs {
		if loc[0] > last {
			pattern.WriteString(regexp.QuoteMeta(trimmed[last:loc[0]]))
		}
		tok := trimmed[loc[0]:loc[1]]
		if def, ok := r.tags[tok]; ok {
			rx := def.Regex
			if !strings.HasPrefix(rx, "(") {
				rx = "(" + rx + ")"
			}
			pattern.WriteString(rx)
			tagOrder = append(tagOrder, tok)
		} else {
			pattern.WriteString(regexp.QuoteMeta(tok))
		}
		last = loc[1]
	}
	if last < len(trimmed) {
		pattern.WriteString(regexp.QuoteMeta(trimmed[last:]))
	}
	pattern.WriteString("$")

	re, err := regexp.Compile(pattern.String())
	if err != nil {
		return nil
	}
	return &compiledPermastruct{
		raw:      structure,
		re:       re,
		tagOrder: tagOrder,
	}
}

// ParseRequest mimics WP::parse_request() + WP_Rewrite permalink resolution using the default router.
func ParseRequest(rawPath string, rawQuery url.Values) MatchResult {
	return defaultRtr.ParseRequest(rawPath, rawQuery)
}

// ParseRequest resolves an incoming HTTP path and query string against this Router's rules and permalink structure.
func (r *Router) ParseRequest(rawPath string, rawQuery url.Values) MatchResult {
	clean := strings.Trim(rawPath, "/")
	clean = strings.TrimPrefix(clean, "index.php/")
	clean = strings.Trim(clean, "/")

	// 1. Special WordPress endpoints
	if clean == "wp-json" || strings.HasPrefix(clean, "wp-json/") {
		route := "/" + strings.TrimPrefix(clean, "wp-json")
		route = "/" + strings.TrimLeft(route, "/")
		return MatchResult{Kind: "rest", RestRoute: route}
	}
	if rr := rawQuery.Get("rest_route"); rr != "" {
		return MatchResult{Kind: "rest", RestRoute: rr}
	}
	if clean == "wp-login.php" {
		return MatchResult{Kind: "login"}
	}
	if clean == "wp-admin/admin-ajax.php" {
		return MatchResult{Kind: "ajax"}
	}
	if clean == "wp-admin" || strings.HasPrefix(clean, "wp-admin/") {
		return MatchResult{Kind: "admin"}
	}

	args := query.QueryArgs{
		PostsPerPage: 10,
		Paged:        1,
	}

	// Standard query-string parameters (?p=, ?page_id=, ?name=, ?pagename=, ?s=, ?cat=, ?paged=, ?feed=, etc.)
	applyQueryValues(&args, rawQuery)

	if clean == "" {
		return finishMatch(args)
	}

	r.mu.RLock()
	topRules := r.topRules
	bottomRules := r.bottomRules
	endpoints := r.endpoints
	catBase := r.categoryBase
	tagBase := r.tagBase
	authorBase := r.authorBase
	compiled := r.compiled
	tags := r.tags
	r.mu.RUnlock()

	// 2. Custom "top" rewrite rules (highest priority, before built-in WP structures)
	if matchCustomRules(clean, topRules, &args) {
		return finishMatch(args)
	}

	// 3. Trailing /feed/
	if clean == "feed" || strings.HasSuffix(clean, "/feed") {
		args.Feed = "rss2"
		clean = strings.TrimSuffix(strings.TrimSuffix(clean, "/feed"), "feed")
		clean = strings.Trim(clean, "/")
		if clean == "" {
			return MatchResult{Kind: "feed", QueryArgs: args}
		}
	}

	// 4. Trailing /page/N
	if m := pagedRe.FindStringSubmatch(clean); m != nil {
		clean = strings.Trim(m[1], "/")
		if pg, err := strconv.Atoi(m[2]); err == nil && pg > 0 {
			args.Paged = pg
		}
		if clean == "" {
			return finishMatch(args)
		}
	}

	// 5. Registered Rewrite Endpoints (e.g. /2026/12/welcome/json/ or /about/embed/2/)
	if len(endpoints) > 0 {
		for _, ep := range endpoints {
			if clean == ep.Name {
				setCustomVar(&args, ep.QueryVar, "")
				clean = ""
				break
			}
			if strings.HasSuffix(clean, "/"+ep.Name) {
				setCustomVar(&args, ep.QueryVar, "")
				clean = strings.TrimSuffix(clean, "/"+ep.Name)
				break
			}
			marker := "/" + ep.Name + "/"
			if idx := strings.LastIndex(clean, marker); idx >= 0 {
				val := clean[idx+len(marker):]
				if !strings.Contains(val, "/") {
					setCustomVar(&args, ep.QueryVar, val)
					clean = clean[:idx]
					break
				}
			}
		}
		if clean == "" {
			return finishMatch(args)
		}
	}

	// 6. Built-in taxonomy/author archives honoring category_base & tag_base
	switch {
	case strings.HasPrefix(clean, catBase+"/"):
		args.CategoryName = lastSegment(strings.TrimPrefix(clean, catBase+"/"))
		return finishMatch(args)
	case strings.HasPrefix(clean, tagBase+"/"):
		args.Tag = lastSegment(strings.TrimPrefix(clean, tagBase+"/"))
		return finishMatch(args)
	case strings.HasPrefix(clean, authorBase+"/"):
		args.AuthorName = lastSegment(strings.TrimPrefix(clean, authorBase+"/"))
		return finishMatch(args)
	case yearRe.MatchString(clean):
		m := yearRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		return finishMatch(args)
	case yearMonRe.MatchString(clean):
		m := yearMonRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		args.MonthNum, _ = strconv.Atoi(m[2])
		return finishMatch(args)
	}

	// 7. Dynamic compiled permalink_structure (e.g. /%year%/%monthnum%/%postname%/, /blog/%postname%/, /archives/%post_id%, /%category%/%postname%/, /%postname%/)
	if compiled != nil && compiled.re != nil {
		if compiled.isBareSlug {
			if !strings.Contains(clean, "/") {
				// Single top-level segment under /%postname%/: check page first, fall back to post
				args.PageName = clean
				args.AmbiguousSlug = true
				return finishMatch(args)
			}
		} else if m := compiled.re.FindStringSubmatch(clean); m != nil {
			for i, tok := range compiled.tagOrder {
				val := m[i+1]
				applyTagValue(&args, tok, val, tags)
			}
			return finishMatch(args)
		}
	}

	// 8. Daily date archive (/YYYY/MM/DD/)
	if yearMonDay.MatchString(clean) {
		m := yearMonDay.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		args.MonthNum, _ = strconv.Atoi(m[2])
		args.Day, _ = strconv.Atoi(m[3])
		return finishMatch(args)
	}

	// 9. Custom "bottom" rewrite rules
	if matchCustomRules(clean, bottomRules, &args) {
		return finishMatch(args)
	}

	// 10. Fallback top-level/hierarchical page slug
	args.PageName = clean
	return finishMatch(args)
}

func finishMatch(args query.QueryArgs) MatchResult {
	kind := "front"
	if args.Feed != "" {
		kind = "feed"
	}
	return MatchResult{Kind: kind, QueryArgs: args}
}

func matchCustomRules(clean string, rules []RewriteRule, args *query.QueryArgs) bool {
	for _, rule := range rules {
		if rule.compiled == nil {
			continue
		}
		m := rule.compiled.FindStringSubmatch(clean)
		if m == nil {
			continue
		}
		expanded := matchesRef.ReplaceAllStringFunc(rule.Query, func(tok string) string {
			sub := matchesRef.FindStringSubmatch(tok)
			idx, _ := strconv.Atoi(sub[1])
			if idx >= 0 && idx < len(m) {
				return url.QueryEscape(m[idx])
			}
			return ""
		})
		qPart := expanded
		if qIdx := strings.IndexByte(expanded, '?'); qIdx >= 0 {
			qPart = expanded[qIdx+1:]
		}
		if vals, err := url.ParseQuery(qPart); err == nil {
			applyQueryValues(args, vals)
		}
		return true
	}
	return false
}

func applyQueryValues(args *query.QueryArgs, vals url.Values) {
	for k, list := range vals {
		if len(list) == 0 {
			continue
		}
		v := list[0]
		switch k {
		case "p":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				args.P = n
			}
		case "page_id":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				args.PageID = n
				args.PostType = []string{"page"}
			}
		case "name":
			if v != "" {
				args.Name = v
			}
		case "pagename":
			if v != "" {
				args.PageName = v
			}
		case "category_name":
			if v != "" {
				args.CategoryName = lastSegment(v)
			}
		case "tag":
			if v != "" {
				args.Tag = lastSegment(v)
			}
		case "author":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				args.Author = n
			}
		case "author_name":
			if v != "" {
				args.AuthorName = v
			}
		case "s":
			if v != "" {
				args.Search = v
			}
		case "year":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				args.Year = n
			}
		case "monthnum":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				args.MonthNum = n
			}
		case "day":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				args.Day = n
			}
		case "paged":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				args.Paged = n
			}
		case "feed":
			if v != "" {
				args.Feed = v
			}
		case "post_type":
			if v != "" {
				args.PostType = []string{v}
			}
		default:
			setCustomVar(args, k, v)
		}
	}
}

func applyTagValue(args *query.QueryArgs, tok, val string, tags map[string]RewriteTag) {
	switch tok {
	case "%year%":
		args.Year, _ = strconv.Atoi(val)
	case "%monthnum%":
		args.MonthNum, _ = strconv.Atoi(val)
	case "%day%":
		args.Day, _ = strconv.Atoi(val)
	case "%postname%":
		args.Name = val
	case "%post_id%":
		args.P, _ = strconv.ParseInt(val, 10, 64)
	case "%category%":
		args.CategoryName = lastSegment(val)
	case "%author%":
		args.AuthorName = val
	default:
		qName := strings.Trim(tok, "%")
		if def, ok := tags[tok]; ok && def.Query != "" {
			qName = strings.TrimSuffix(def.Query, "=")
		}
		setCustomVar(args, qName, val)
	}
}

func setCustomVar(args *query.QueryArgs, key, val string) {
	if args.CustomVars == nil {
		args.CustomVars = make(map[string]string)
	}
	args.CustomVars[key] = val
}

// FormatPostPermalink formats a post/page permalink according to WordPress's permalink_structure option.
func FormatPostPermalink(homeURL, permalinkStructure string, post query.Post, primaryCategory, authorNicename string) string {
	base := strings.TrimRight(homeURL, "/")
	structStr := strings.TrimSpace(permalinkStructure)

	// Plain permalinks (?p=ID / ?page_id=ID)
	if structStr == "" {
		if post.PostType == "page" {
			return fmt.Sprintf("%s/?page_id=%d", base, post.ID)
		}
		if post.PostType != "" && post.PostType != "post" {
			return fmt.Sprintf("%s/?post_type=%s&p=%d", base, url.QueryEscape(post.PostType), post.ID)
		}
		return fmt.Sprintf("%s/?p=%d", base, post.ID)
	}

	trailingSlash := ""
	if strings.HasSuffix(structStr, "/") {
		trailingSlash = "/"
	}

	// Pages always use /{post_name}/ (matching trailing slash of structure)
	if post.PostType == "page" {
		return fmt.Sprintf("%s/%s%s", base, post.PostName, trailingSlash)
	}
	// Custom post types default to /{post_type}/{post_name}/
	if post.PostType != "" && post.PostType != "post" {
		return fmt.Sprintf("%s/%s/%s%s", base, post.PostType, post.PostName, trailingSlash)
	}

	// Extract date/time parts from post.PostDate ("YYYY-MM-DD HH:MM:SS")
	year, month, day, hour, minute, second := "1970", "01", "01", "00", "00", "00"
	if len(post.PostDate) >= 10 {
		year = post.PostDate[0:4]
		month = post.PostDate[5:7]
		day = post.PostDate[8:10]
	}
	if len(post.PostDate) >= 19 {
		hour = post.PostDate[11:13]
		minute = post.PostDate[14:16]
		second = post.PostDate[17:19]
	}
	if primaryCategory == "" {
		primaryCategory = "uncategorized"
	}
	if authorNicename == "" {
		authorNicename = "admin"
	}

	repl := strings.NewReplacer(
		"%year%", year,
		"%monthnum%", month,
		"%day%", day,
		"%hour%", hour,
		"%minute%", minute,
		"%second%", second,
		"%postname%", post.PostName,
		"%post_id%", strconv.FormatInt(post.ID, 10),
		"%category%", primaryCategory,
		"%author%", authorNicename,
	)
	path := repl.Replace(structStr)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

// FormatTermLink formats a taxonomy archive URL honoring category_base and tag_base.
func FormatTermLink(homeURL, taxonomy, slug, categoryBase, tagBase string) string {
	base := strings.TrimRight(homeURL, "/")
	prefix := taxonomy
	switch taxonomy {
	case "category":
		if cb := strings.Trim(categoryBase, "/"); cb != "" {
			prefix = cb
		}
	case "post_tag":
		if tb := strings.Trim(tagBase, "/"); tb != "" {
			prefix = tb
		} else {
			prefix = "tag"
		}
	}
	return fmt.Sprintf("%s/%s/%s/", base, prefix, slug)
}

func lastSegment(p string) string {
	p = strings.Trim(p, "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}
