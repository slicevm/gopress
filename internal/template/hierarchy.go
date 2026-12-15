package template

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/gopress/gopress/internal/query"
	"github.com/gopress/gopress/internal/security"
)

// ResolvedTemplate identifies the chosen theme template file and whether it is a Block HTML template or Classic PHP template.
type ResolvedTemplate struct {
	Kind       string   `json:"kind"`        // "php", "block", or "fallback"
	RelPath    string   `json:"rel_path"`    // Relative to theme root (e.g. "single.php" or "templates/single.html")
	AbsPath    string   `json:"abs_path"`    // Safely resolved absolute path
	Candidates []string `json:"candidates"`  // Ordered hierarchy candidates checked
	IsBlock    bool     `json:"is_block"`
}

// BlockStyleVariation represents a WordPress 6.6+ block style variation JSON (<theme>/styles/**/*.json).
type BlockStyleVariation struct {
	Slug       string         `json:"slug"`
	Title      string         `json:"title"`
	BlockTypes []string       `json:"blockTypes"`
	Styles     map[string]any `json:"styles"`
}

// ThemeJSON represents a parsed WordPress block theme theme.json file.
type ThemeJSON struct {
	Version         int                   `json:"version"`
	Settings        map[string]any        `json:"settings"`
	Styles          map[string]any        `json:"styles"`
	BlockVariations []BlockStyleVariation `json:"-"`
}

// IsBlockTheme reports whether themeDir contains a WordPress block theme (templates/index.html).
func IsBlockTheme(themeDir string) bool {
	p, err := security.SafeJoin(themeDir, "templates/index.html")
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// LoadThemeJSON loads and parses theme.json if present.
func LoadThemeJSON(themeDir string) (*ThemeJSON, error) {
	p, err := security.SafeJoin(themeDir, "theme.json")
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var tj ThemeJSON
	if err := json.Unmarshal(raw, &tj); err != nil {
		return nil, err
	}
	return &tj, nil
}

// CandidatesForQuery returns the ordered WordPress Template Hierarchy base names (without extension).
func CandidatesForQuery(q *query.WPQuery) []string {
	var c []string
	cur := q.CurrentPost()

	switch {
	case q.Is404:
		c = append(c, "404")
	case q.IsSearch:
		c = append(c, "search")
	case q.IsFrontPage:
		c = append(c, "front-page")
		if q.IsPage && cur != nil {
			if cur.PostName != "" {
				c = append(c, "page-"+cur.PostName)
			}
			c = append(c, "page", "singular")
		} else {
			c = append(c, "home")
		}
	case q.IsHome:
		c = append(c, "home")
	case q.IsSingle && cur != nil:
		c = append(c,
			"single-"+cur.PostType+"-"+cur.PostName,
			"single-"+cur.PostType,
			"single",
			"singular",
		)
	case q.IsPage && cur != nil:
		c = append(c,
			"page-"+cur.PostName,
			"page",
			"singular",
		)
	case q.IsCategory:
		if q.Args.CategoryName != "" {
			c = append(c, "category-"+q.Args.CategoryName)
		}
		c = append(c, "category", "archive")
	case q.IsTag:
		if q.Args.Tag != "" {
			c = append(c, "tag-"+q.Args.Tag)
		}
		c = append(c, "tag", "archive")
	case q.IsArchive:
		c = append(c, "archive")
	}
	c = append(c, "index")
	return c
}

// Resolve finds the first matching template inside themeDir (checking block templates/*.html if block theme,
// then classic *.php templates), strictly jailed via security.SafeJoin.
func Resolve(themeDir string, q *query.WPQuery) ResolvedTemplate {
	bases := CandidatesForQuery(q)
	res := ResolvedTemplate{Kind: "fallback"}

	if themeDir == "" {
		return res
	}
	blockTheme := IsBlockTheme(themeDir)

	if blockTheme {
		for _, base := range bases {
			rel := filepath.ToSlash(filepath.Join("templates", base+".html"))
			res.Candidates = append(res.Candidates, rel)
			abs, err := security.SafeJoin(themeDir, rel)
			if err == nil {
				if st, err := os.Stat(abs); err == nil && !st.IsDir() {
					res.Kind = "block"
					res.RelPath = rel
					res.AbsPath = abs
					res.IsBlock = true
					return res
				}
			}
		}
	}

	for _, base := range bases {
		rel := base + ".php"
		res.Candidates = append(res.Candidates, rel)
		abs, err := security.SafeJoin(themeDir, rel)
		if err == nil {
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				res.Kind = "php"
				res.RelPath = rel
				res.AbsPath = abs
				return res
			}
		}
	}
	return res
}
