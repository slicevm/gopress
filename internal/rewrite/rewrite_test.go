package rewrite

import (
	"net/url"
	"testing"
)

func TestParseRequestPermalinks(t *testing.T) {
	cases := []struct {
		path string
		qs   string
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
