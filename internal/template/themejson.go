package template

import (
	"fmt"
	"regexp"
	"strings"
)

var safeSlugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func cleanCSSSlug(s string) string {
	return safeSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
}

func safeCSSVal(v string) string {
	v = strings.TrimSpace(v)
	// Strip characters that could break out of a CSS declaration block
	v = strings.ReplaceAll(v, "{", "")
	v = strings.ReplaceAll(v, "}", "")
	v = strings.ReplaceAll(v, ";", "")
	v = strings.ReplaceAll(v, "<", "")
	return v
}

// GenerateGlobalStylesCSS converts a WordPress theme.json document into standard
// WordPress --wp--preset--* CSS custom properties, utility classes, and body styles.
func (tj *ThemeJSON) GenerateGlobalStylesCSS() string {
	if tj == nil {
		return ""
	}
	var vars []string
	var utils []string
	var bodyDecls []string

	if settings := tj.Settings; settings != nil {
		// Color palette -> --wp--preset--color--{slug} + .has-{slug}-color / -background-color
		if colorSec, ok := settings["color"].(map[string]any); ok {
			if palette, ok := colorSec["palette"].([]any); ok {
				for _, item := range palette {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					col := safeCSSVal(fmt.Sprint(m["color"]))
					if slug == "" || col == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--color--%s: %s;", slug, col))
					utils = append(utils,
						fmt.Sprintf(".has-%s-color { color: var(--wp--preset--color--%s) !important; }", slug, slug),
						fmt.Sprintf(".has-%s-background-color { background-color: var(--wp--preset--color--%s) !important; }", slug, slug),
					)
				}
			}
		}

		// Typography fontSizes & fontFamilies
		if typoSec, ok := settings["typography"].(map[string]any); ok {
			if sizes, ok := typoSec["fontSizes"].([]any); ok {
				for _, item := range sizes {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					sz := safeCSSVal(fmt.Sprint(m["size"]))
					if slug == "" || sz == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--font-size--%s: %s;", slug, sz))
					utils = append(utils, fmt.Sprintf(".has-%s-font-size { font-size: var(--wp--preset--font-size--%s) !important; }", slug, slug))
				}
			}
			if fams, ok := typoSec["fontFamilies"].([]any); ok {
				for _, item := range fams {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					ff := safeCSSVal(fmt.Sprint(m["fontFamily"]))
					if slug == "" || ff == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--font-family--%s: %s;", slug, ff))
					utils = append(utils, fmt.Sprintf(".has-%s-font-family { font-family: var(--wp--preset--font-family--%s) !important; }", slug, slug))
				}
			}
		}

		// Spacing sizes
		if spaceSec, ok := settings["spacing"].(map[string]any); ok {
			if sizes, ok := spaceSec["spacingSizes"].([]any); ok {
				for _, item := range sizes {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					sz := safeCSSVal(fmt.Sprint(m["size"]))
					if slug == "" || sz == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--spacing--%s: %s;", slug, sz))
				}
			}
		}

		// Layout sizes
		if layoutSec, ok := settings["layout"].(map[string]any); ok {
			if cs, ok := layoutSec["contentSize"].(string); ok && cs != "" {
				vars = append(vars, fmt.Sprintf("--wp--style--global--content-size: %s;", safeCSSVal(cs)))
			}
			if ws, ok := layoutSec["wideSize"].(string); ok && ws != "" {
				vars = append(vars, fmt.Sprintf("--wp--style--global--wide-size: %s;", safeCSSVal(ws)))
			}
		}
	}

	// Root body styles from theme.json styles
	if styles := tj.Styles; styles != nil {
		if c, ok := styles["color"].(map[string]any); ok {
			if bg, ok := c["background"].(string); ok && bg != "" {
				bodyDecls = append(bodyDecls, fmt.Sprintf("background-color: %s;", safeCSSVal(bg)))
			}
			if txt, ok := c["text"].(string); ok && txt != "" {
				bodyDecls = append(bodyDecls, fmt.Sprintf("color: %s;", safeCSSVal(txt)))
			}
		}
		if t, ok := styles["typography"].(map[string]any); ok {
			if ff, ok := t["fontFamily"].(string); ok && ff != "" {
				bodyDecls = append(bodyDecls, fmt.Sprintf("font-family: %s;", safeCSSVal(ff)))
			}
			if fs, ok := t["fontSize"].(string); ok && fs != "" {
				bodyDecls = append(bodyDecls, fmt.Sprintf("font-size: %s;", safeCSSVal(fs)))
			}
			if lh, ok := t["lineHeight"].(string); ok && lh != "" {
				bodyDecls = append(bodyDecls, fmt.Sprintf("line-height: %s;", safeCSSVal(lh)))
			}
		}
	}

	var out strings.Builder
	if len(vars) > 0 {
		out.WriteString(":root { ")
		out.WriteString(strings.Join(vars, " "))
		out.WriteString(" }\n")
	}
	if len(bodyDecls) > 0 {
		out.WriteString("body { ")
		out.WriteString(strings.Join(bodyDecls, " "))
		out.WriteString(" }\n")
	}
	if len(utils) > 0 {
		out.WriteString(strings.Join(utils, "\n"))
		out.WriteByte('\n')
	}
	return out.String()
}
