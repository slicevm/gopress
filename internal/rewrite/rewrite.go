package rewrite

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gopress/gopress/internal/query"
)

// MatchResult describes how a WordPress request URL was parsed.
type MatchResult struct {
	Kind      string          // "front", "rest", "admin", "login", "ajax", "feed"
	RestRoute string          // When Kind == "rest" (e.g. "/wp/v2/posts")
	QueryArgs query.QueryArgs // Parsed WP_Query arguments
}

var (
	datePostRe = regexp.MustCompile(`^(\d{4})/(\d{2})/([^/]+)$`)
	dateDayRe  = regexp.MustCompile(`^(\d{4})/(\d{2})/(\d{2})/([^/]+)$`)
	yearRe     = regexp.MustCompile(`^(\d{4})$`)
	yearMonRe  = regexp.MustCompile(`^(\d{4})/(\d{2})$`)
	pagedRe    = regexp.MustCompile(`^(.*?)/?page/(\d+)$`)
)

// ParseRequest mimics WP::parse_request() + WP_Rewrite permalink resolution.
func ParseRequest(rawPath string, rawQuery url.Values) MatchResult {
	clean := strings.Trim(rawPath, "/")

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

	// Query-string parameters (?p=, ?page_id=, ?s=, ?cat=, ?paged=, ?feed=)
	if p, err := strconv.ParseInt(rawQuery.Get("p"), 10, 64); err == nil && p > 0 {
		args.P = p
	}
	if pid, err := strconv.ParseInt(rawQuery.Get("page_id"), 10, 64); err == nil && pid > 0 {
		args.PageID = pid
		args.PostType = []string{"page"}
	}
	if s := rawQuery.Get("s"); s != "" {
		args.Search = s
	}
	if pg, err := strconv.Atoi(rawQuery.Get("paged")); err == nil && pg > 0 {
		args.Paged = pg
	}
	if f := rawQuery.Get("feed"); f != "" {
		args.Feed = f
	}

	if clean == "" {
		kind := "front"
		if args.Feed != "" {
			kind = "feed"
		}
		return MatchResult{Kind: kind, QueryArgs: args}
	}

	// Trailing /feed/
	if clean == "feed" || strings.HasSuffix(clean, "/feed") {
		args.Feed = "rss2"
		clean = strings.TrimSuffix(strings.TrimSuffix(clean, "/feed"), "feed")
		clean = strings.Trim(clean, "/")
		if clean == "" {
			return MatchResult{Kind: "feed", QueryArgs: args}
		}
	}

	// Trailing /page/N
	if m := pagedRe.FindStringSubmatch(clean); m != nil {
		clean = strings.Trim(m[1], "/")
		if pg, err := strconv.Atoi(m[2]); err == nil && pg > 0 {
			args.Paged = pg
		}
		if clean == "" {
			return MatchResult{Kind: "front", QueryArgs: args}
		}
	}

	// Standard WordPress pretty permalink patterns
	switch {
	case strings.HasPrefix(clean, "category/"):
		args.CategoryName = lastSegment(strings.TrimPrefix(clean, "category/"))
	case strings.HasPrefix(clean, "tag/"):
		args.Tag = lastSegment(strings.TrimPrefix(clean, "tag/"))
	case dateDayRe.MatchString(clean):
		m := dateDayRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		args.MonthNum, _ = strconv.Atoi(m[2])
		args.Day, _ = strconv.Atoi(m[3])
		args.Name = m[4]
	case datePostRe.MatchString(clean):
		m := datePostRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		args.MonthNum, _ = strconv.Atoi(m[2])
		args.Name = m[3]
	case yearMonRe.MatchString(clean):
		m := yearMonRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
		args.MonthNum, _ = strconv.Atoi(m[2])
	case yearRe.MatchString(clean):
		m := yearRe.FindStringSubmatch(clean)
		args.Year, _ = strconv.Atoi(m[1])
	default:
		// Top-level slug: could be a page OR a post (when /%postname%/ is used)
		args.PageName = clean
	}

	kind := "front"
	if args.Feed != "" {
		kind = "feed"
	}
	return MatchResult{Kind: kind, QueryArgs: args}
}

func lastSegment(p string) string {
	p = strings.Trim(p, "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}
