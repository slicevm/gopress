package rewrite

import (
	"net/url"
	"testing"

	"github.com/gopress/gopress/internal/query"
)

func TestParseRequestPermalinks(t *testing.T) {
	cases := []struct {
		path  string
		qs    string
		check func(t *testing.T, r MatchResult)
	}{
		{"/", "", func(t *testing.T, r MatchResult) {
			if r.Kind != "front" || r.QueryArgs.Paged != 1 {
				t.Fatalf("unexpected home result: %#v", r)
			}
		}},
		{"/2026/12/welcome-to-gopress/", "", func(t *testing.T, r MatchResult) {
			if r.QueryArgs.Year != 2026 || r.QueryArgs.MonthNum != 12 || r.QueryArgs.Name != "welcome-to-gopress" {
				t.Fatalf("unexpected date post: %#v", r.QueryArgs)
			}
		}},
		{"/category/engineering/page/2/", "", func(t *testing.T, r MatchResult) {
			if r.QueryArgs.CategoryName != "engineering" || r.QueryArgs.Paged != 2 {
				t.Fatalf("unexpected category: %#v", r.QueryArgs)
			}
		}},
		{"/contact/", "", func(t *testing.T, r MatchResult) {
			if r.QueryArgs.PageName != "contact" {
				t.Fatalf("unexpected page: %#v", r.QueryArgs)
			}
		}},
		{"/wp-json/contact-form-7/v1/contact-forms/5/feedback", "", func(t *testing.T, r MatchResult) {
			if r.Kind != "rest" || r.RestRoute != "/contact-form-7/v1/contact-forms/5/feedback" {
				t.Fatalf("unexpected rest route: %#v", r)
			}
		}},
		{"/feed/", "", func(t *testing.T, r MatchResult) {
			if r.Kind != "feed" || r.QueryArgs.Feed != "rss2" {
				t.Fatalf("unexpected feed: %#v", r)
			}
		}},
	}

	for _, tc := range cases {
		vals, _ := url.ParseQuery(tc.qs)
		got := ParseRequest(tc.path, vals)
		tc.check(t, got)
	}
}

func TestCustomPermalinkStructuresAndWPRewrite(t *testing.T) {
	// 1. /%postname%/ marks single slugs as AmbiguousSlug so WP_Query checks page then post
	rPostname := NewRouter("/%postname%/", "topics", "labels")
	m := rPostname.ParseRequest("/hello-world/", url.Values{})
	if m.QueryArgs.PageName != "hello-world" || !m.QueryArgs.AmbiguousSlug {
		t.Fatalf("expected ambiguous slug for /%%postname%%/, got %#v", m.QueryArgs)
	}
	// Custom category_base & tag_base & author archive
	mCat := rPostname.ParseRequest("/topics/engineering/", url.Values{})
	if mCat.QueryArgs.CategoryName != "engineering" {
		t.Fatalf("expected category_name=engineering via custom category_base, got %#v", mCat.QueryArgs)
	}
	mTag := rPostname.ParseRequest("/labels/golang/", url.Values{})
	if mTag.QueryArgs.Tag != "golang" {
		t.Fatalf("expected tag=golang via custom tag_base, got %#v", mTag.QueryArgs)
	}
	mAuth := rPostname.ParseRequest("/author/alice/", url.Values{})
	if mAuth.QueryArgs.AuthorName != "alice" {
		t.Fatalf("expected author_name=alice, got %#v", mAuth.QueryArgs)
	}

	// 2. /archives/%post_id% (numeric structure without trailing slash)
	rNum := NewRouter("/archives/%post_id%", "", "")
	mNum := rNum.ParseRequest("/archives/42", url.Values{})
	if mNum.QueryArgs.P != 42 {
		t.Fatalf("expected P=42, got %#v", mNum.QueryArgs)
	}

	// 3. /%category%/%postname%/ still keeps /2026/12/ as date archive!
	rCatPost := NewRouter("/%category%/%postname%/", "", "")
	mCP := rCatPost.ParseRequest("/engineering/fast-go/", url.Values{})
	if mCP.QueryArgs.CategoryName != "engineering" || mCP.QueryArgs.Name != "fast-go" {
		t.Fatalf("expected category+postname, got %#v", mCP.QueryArgs)
	}
	mDate := rCatPost.ParseRequest("/2026/12/", url.Values{})
	if mDate.QueryArgs.Year != 2026 || mDate.QueryArgs.MonthNum != 12 || mDate.QueryArgs.Name != "" {
		t.Fatalf("expected date archive for /2026/12/, got %#v", mDate.QueryArgs)
	}

	// 4. Custom add_rewrite_rule (top), add_rewrite_tag, and add_rewrite_endpoint
	rCustom := NewRouter("/%year%/%monthnum%/%postname%/", "", "")
	if err := rCustom.AddRule(`^docs/([^/]+)/([^/]+)/?$`, `index.php?pagename=docs&section=$matches[1]&doc=$matches[2]`, "top"); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	rCustom.AddEndpoint("json", EPPermalink|EPPages, "json")

	mRule := rCustom.ParseRequest("/docs/api/webhooks/", url.Values{})
	if mRule.QueryArgs.PageName != "docs" || mRule.QueryArgs.CustomVars["section"] != "api" || mRule.QueryArgs.CustomVars["doc"] != "webhooks" {
		t.Fatalf("custom top rule failed: %#v", mRule.QueryArgs)
	}

	mEp := rCustom.ParseRequest("/2026/12/welcome-to-gopress/json/v2/", url.Values{})
	if mEp.QueryArgs.Year != 2026 || mEp.QueryArgs.MonthNum != 12 || mEp.QueryArgs.Name != "welcome-to-gopress" || mEp.QueryArgs.CustomVars["json"] != "v2" {
		t.Fatalf("rewrite endpoint failed: %#v", mEp.QueryArgs)
	}

	// 5. Custom rewrite tag in custom permalink structure
	rTag := NewRouter("/shop/%sku%/%postname%/", "", "")
	rTag.AddTag("%sku%", "([A-Z0-9-]+)", "sku=")
	mTagPost := rTag.ParseRequest("/shop/GP-100/widget/", url.Values{})
	if mTagPost.QueryArgs.CustomVars["sku"] != "GP-100" || mTagPost.QueryArgs.Name != "widget" {
		t.Fatalf("custom rewrite tag failed: %#v", mTagPost.QueryArgs)
	}
}

func TestFormatPostPermalinkAndTermLink(t *testing.T) {
	post := query.Post{
		ID:       42,
		PostType: "post",
		PostName: "welcome-to-gopress",
		PostDate: "2026-12-08 14:30:05",
	}
	page := query.Post{
		ID:       7,
		PostType: "page",
		PostName: "about",
	}

	cases := []struct {
		structure string
		p         query.Post
		want      string
	}{
		{"", post, "http://localhost:8080/?p=42"},
		{"", page, "http://localhost:8080/?page_id=7"},
		{"/%postname%/", post, "http://localhost:8080/welcome-to-gopress/"},
		{"/%postname%", post, "http://localhost:8080/welcome-to-gopress"},
		{"/%year%/%monthnum%/%postname%/", post, "http://localhost:8080/2026/12/welcome-to-gopress/"},
		{"/%year%/%monthnum%/%day%/%postname%/", post, "http://localhost:8080/2026/12/08/welcome-to-gopress/"},
		{"/archives/%post_id%", post, "http://localhost:8080/archives/42"},
		{"/%category%/%postname%/", post, "http://localhost:8080/engineering/welcome-to-gopress/"},
		{"/%year%/%monthnum%/%postname%/", page, "http://localhost:8080/about/"},
	}
	for _, tc := range cases {
		got := FormatPostPermalink("http://localhost:8080", tc.structure, tc.p, "engineering", "alice")
		if got != tc.want {
			t.Errorf("structure=%q postType=%s: want %q, got %q", tc.structure, tc.p.PostType, tc.want, got)
		}
	}

	if got := FormatTermLink("http://localhost:8080", "category", "engineering", "topics", ""); got != "http://localhost:8080/topics/engineering/" {
		t.Fatalf("custom category_base link mismatch: %q", got)
	}
	if got := FormatTermLink("http://localhost:8080", "post_tag", "go", "", "labels"); got != "http://localhost:8080/labels/go/" {
		t.Fatalf("custom tag_base link mismatch: %q", got)
	}
}
