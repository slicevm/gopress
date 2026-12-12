package template

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gopress/gopress/internal/security"
)

var safeSlugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
var wpPresetVarRe = regexp.MustCompile(`var:preset\|([a-zA-Z0-9_-]+)\|([a-zA-Z0-9_-]+)`)

func cleanCSSSlug(s string) string {
	return safeSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
}

func safeCSSVal(v string) string {
	v = strings.TrimSpace(v)
	v = wpPresetVarRe.ReplaceAllStringFunc(v, func(m string) string {
		parts := wpPresetVarRe.FindStringSubmatch(m)
		if len(parts) == 3 {
			return fmt.Sprintf("var(--wp--preset--%s--%s)", cleanCSSSlug(parts[1]), cleanCSSSlug(parts[2]))
		}
		return m
	})
	// Strip characters that could break out of a CSS declaration block
	v = strings.ReplaceAll(v, "{", "")
	v = strings.ReplaceAll(v, "}", "")
	v = strings.ReplaceAll(v, ";", "")
	v = strings.ReplaceAll(v, "<", "")
	return v
}

func deepMergeMaps(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if ovMap, ok := v.(map[string]any); ok {
			if baseMap, ok2 := out[k].(map[string]any); ok2 {
				out[k] = deepMergeMaps(baseMap, ovMap)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// LoadThemeJSONMerged loads parent theme.json (if any), merges child theme.json on top,
// and optionally merges user Site Editor global styles JSON on top.
func LoadThemeJSONMerged(themeDir, parentDir string, userStylesJSON string) (*ThemeJSON, error) {
	var merged *ThemeJSON
	if parentDir != "" && parentDir != themeDir {
		if ptj, err := LoadThemeJSON(parentDir); err == nil && ptj != nil {
			merged = ptj
		}
	}
	if ctj, err := LoadThemeJSON(themeDir); err == nil && ctj != nil {
		if merged == nil {
			merged = ctj
		} else {
			if ctj.Version > merged.Version {
				merged.Version = ctj.Version
			}
			merged.Settings = deepMergeMaps(merged.Settings, ctj.Settings)
			merged.Styles = deepMergeMaps(merged.Styles, ctj.Styles)
		}
	}
	if strings.TrimSpace(userStylesJSON) != "" {
		var utj ThemeJSON
		if err := json.Unmarshal([]byte(userStylesJSON), &utj); err == nil {
			if merged == nil {
				merged = &utj
			} else {
				merged.Settings = deepMergeMaps(merged.Settings, utj.Settings)
				merged.Styles = deepMergeMaps(merged.Styles, utj.Styles)
			}
		}
	}
	if merged == nil {
		return nil, os.ErrNotExist
	}
	return merged, nil
}

// LoadStyleVariations lists optional theme style variations in <themeDir>/styles/*.json.
func LoadStyleVariations(themeDir string) []string {
	stylesDir, err := security.SafeJoin(themeDir, "styles")
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(stylesDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			out = append(out, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	sort.Strings(out)
	return out
}

func emitStyleProps(styleMap map[string]any) []string {
	var decls []string
	if c, ok := styleMap["color"].(map[string]any); ok {
		if bg, ok := c["background"].(string); ok && bg != "" {
			decls = append(decls, fmt.Sprintf("background-color: %s;", safeCSSVal(bg)))
		}
		if grad, ok := c["gradient"].(string); ok && grad != "" {
			decls = append(decls, fmt.Sprintf("background: %s;", safeCSSVal(grad)))
		}
		if txt, ok := c["text"].(string); ok && txt != "" {
			decls = append(decls, fmt.Sprintf("color: %s;", safeCSSVal(txt)))
		}
	}
	if t, ok := styleMap["typography"].(map[string]any); ok {
		if ff, ok := t["fontFamily"].(string); ok && ff != "" {
			decls = append(decls, fmt.Sprintf("font-family: %s;", safeCSSVal(ff)))
		}
		if fs, ok := t["fontSize"].(string); ok && fs != "" {
			decls = append(decls, fmt.Sprintf("font-size: %s;", safeCSSVal(fs)))
		}
		if fw, ok := t["fontWeight"].(string); ok && fw != "" {
			decls = append(decls, fmt.Sprintf("font-weight: %s;", safeCSSVal(fw)))
		}
		if lh, ok := t["lineHeight"].(string); ok && lh != "" {
			decls = append(decls, fmt.Sprintf("line-height: %s;", safeCSSVal(lh)))
		}
		if ls, ok := t["letterSpacing"].(string); ok && ls != "" {
			decls = append(decls, fmt.Sprintf("letter-spacing: %s;", safeCSSVal(ls)))
		}
		if td, ok := t["textDecoration"].(string); ok && td != "" {
			decls = append(decls, fmt.Sprintf("text-decoration: %s;", safeCSSVal(td)))
		}
		if tt, ok := t["textTransform"].(string); ok && tt != "" {
			decls = append(decls, fmt.Sprintf("text-transform: %s;", safeCSSVal(tt)))
		}
		if fst, ok := t["fontStyle"].(string); ok && fst != "" {
			decls = append(decls, fmt.Sprintf("font-style: %s;", safeCSSVal(fst)))
		}
	}
	if sp, ok := styleMap["spacing"].(map[string]any); ok {
		for _, prop := range []string{"padding", "margin"} {
			if pm, ok := sp[prop].(map[string]any); ok {
				for _, side := range []string{"top", "right", "bottom", "left"} {
					if sv, ok := pm[side].(string); ok && sv != "" {
						decls = append(decls, fmt.Sprintf("%s-%s: %s;", prop, side, safeCSSVal(sv)))
					}
				}
			} else if ps, ok := sp[prop].(string); ok && ps != "" {
				decls = append(decls, fmt.Sprintf("%s: %s;", prop, safeCSSVal(ps)))
			}
		}
		if gap, ok := sp["blockGap"].(string); ok && gap != "" {
			decls = append(decls, fmt.Sprintf("gap: %s;", safeCSSVal(gap)))
		}
	}
	if bd, ok := styleMap["border"].(map[string]any); ok {
		if r, ok := bd["radius"].(string); ok && r != "" {
			decls = append(decls, fmt.Sprintf("border-radius: %s;", safeCSSVal(r)))
		}
		if c, ok := bd["color"].(string); ok && c != "" {
			decls = append(decls, fmt.Sprintf("border-color: %s;", safeCSSVal(c)))
		}
		if w, ok := bd["width"].(string); ok && w != "" {
			decls = append(decls, fmt.Sprintf("border-width: %s;", safeCSSVal(w)))
		}
	}
	return decls
}

// GenerateGlobalStylesCSS converts a WordPress theme.json v2/v3 document into standard
// WordPress --wp--preset--* CSS custom properties, @font-face rules, utility classes,
// core FSE layout rules, element styles, and block-level styles.
func (tj *ThemeJSON) GenerateGlobalStylesCSS(themeBaseURL ...string) string {
	if tj == nil {
		return ""
	}
	baseURL := ""
	if len(themeBaseURL) > 0 {
		baseURL = strings.TrimRight(themeBaseURL[0], "/")
	}

	var fontFaces []string
	var vars []string
	var utils []string
	var bodyDecls []string
	var extraRules []string

	if settings := tj.Settings; settings != nil {
		// Color palette & gradients -> --wp--preset--color--* / --wp--preset--gradient--*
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
						fmt.Sprintf(".has-%s-border-color { border-color: var(--wp--preset--color--%s) !important; }", slug, slug),
					)
				}
			}
			if grads, ok := colorSec["gradients"].([]any); ok {
				for _, item := range grads {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					grad := safeCSSVal(fmt.Sprint(m["gradient"]))
					if slug == "" || grad == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--gradient--%s: %s;", slug, grad))
					utils = append(utils, fmt.Sprintf(".has-%s-gradient-background { background: var(--wp--preset--gradient--%s) !important; }", slug, slug))
				}
			}
		}

		// Typography fontSizes, fontFamilies & @font-face declarations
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
					if faces, ok := m["fontFace"].([]any); ok && baseURL != "" {
						for _, f := range faces {
							fm, ok := f.(map[string]any)
							if !ok {
								continue
							}
							famName := safeCSSVal(fmt.Sprint(fm["fontFamily"]))
							weight := safeCSSVal(fmt.Sprint(fm["fontWeight"]))
							style := safeCSSVal(fmt.Sprint(fm["fontStyle"]))
							if style == "" || style == "<nil>" {
								style = "normal"
							}
							if weight == "" || weight == "<nil>" {
								weight = "400"
							}
							var srcs []string
							if srcList, ok := fm["src"].([]any); ok {
								for _, s := range srcList {
									rawSrc := strings.TrimSpace(fmt.Sprint(s))
									if strings.HasPrefix(rawSrc, "file:./") {
										rel := filepath.ToSlash(strings.TrimPrefix(rawSrc, "file:./"))
										srcs = append(srcs, fmt.Sprintf("url('%s/%s')", baseURL, safeCSSVal(rel)))
									}
								}
							}
							if famName != "" && len(srcs) > 0 {
								fontFaces = append(fontFaces, fmt.Sprintf(
									"@font-face { font-family: '%s'; font-style: %s; font-weight: %s; font-display: swap; src: %s; }",
									famName, style, weight, strings.Join(srcs, ", "),
								))
							}
						}
					}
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

		// Shadow presets
		if shadowSec, ok := settings["shadow"].(map[string]any); ok {
			if presets, ok := shadowSec["presets"].([]any); ok {
				for _, item := range presets {
					m, ok := item.(map[string]any)
					if !ok {
						continue
					}
					slug := cleanCSSSlug(fmt.Sprint(m["slug"]))
					sh := safeCSSVal(fmt.Sprint(m["shadow"]))
					if slug == "" || sh == "" {
						continue
					}
					vars = append(vars, fmt.Sprintf("--wp--preset--shadow--%s: %s;", slug, sh))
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

	// Root body styles, element styles, and block-level styles from theme.json `styles`
	if styles := tj.Styles; styles != nil {
		bodyDecls = append(bodyDecls, emitStyleProps(styles)...)

		if elems, ok := styles["elements"].(map[string]any); ok {
			elemSel := map[string]string{
				"link":    "a",
				"heading": "h1, h2, h3, h4, h5, h6",
				"h1":      "h1",
				"h2":      "h2",
				"h3":      "h3",
				"h4":      "h4",
				"h5":      "h5",
				"h6":      "h6",
				"button":  ".wp-element-button, .wp-block-button__link",
				"caption": ".wp-element-caption, figcaption",
			}
			elemKeys := make([]string, 0, len(elems))
			for k := range elems {
				elemKeys = append(elemKeys, k)
			}
			sort.Strings(elemKeys)
			for _, k := range elemKeys {
				sel := elemSel[k]
				if sel == "" {
					continue
				}
				if em, ok := elems[k].(map[string]any); ok {
					if d := emitStyleProps(em); len(d) > 0 {
						extraRules = append(extraRules, fmt.Sprintf("%s { %s }", sel, strings.Join(d, " ")))
					}
				}
			}
		}

		if blocks, ok := styles["blocks"].(map[string]any); ok {
			bKeys := make([]string, 0, len(blocks))
			for k := range blocks {
				bKeys = append(bKeys, k)
			}
			sort.Strings(bKeys)
			for _, bName := range bKeys {
				bm, ok := blocks[bName].(map[string]any)
				if !ok {
					continue
				}
				short := strings.TrimPrefix(bName, "core/")
				sel := ".wp-block-" + cleanCSSSlug(short)
				if d := emitStyleProps(bm); len(d) > 0 {
					extraRules = append(extraRules, fmt.Sprintf("%s { %s }", sel, strings.Join(d, " ")))
				}
			}
		}
	}

	var out strings.Builder
	for _, ff := range fontFaces {
		out.WriteString(ff)
		out.WriteByte('\n')
	}
	if len(vars) > 0 {
		out.WriteString(":root { ")
		out.WriteString(strings.Join(vars, " "))
		out.WriteString(" }\n")
	}
	// Core WordPress FSE Layout CSS (constrained / flex / grid / wide / full)
	out.WriteString(`body { margin: 0; }
.wp-site-blocks { min-height: 100vh; display: flex; flex-direction: column; }
.is-layout-constrained > :where(:not(.alignleft):not(.alignright):not(.alignfull)) { max-width: var(--wp--style--global--content-size, 720px); margin-left: auto !important; margin-right: auto !important; }
.is-layout-constrained > .alignwide { max-width: var(--wp--style--global--wide-size, 1280px); margin-left: auto !important; margin-right: auto !important; }
.is-layout-constrained > .alignfull { max-width: none; }
.is-layout-flex { display: flex; flex-wrap: wrap; align-items: center; gap: var(--wp--preset--spacing--30, 1rem); }
.is-layout-grid { display: grid; gap: var(--wp--preset--spacing--30, 1rem); }
.wp-block-post-template { list-style: none; padding-left: 0; margin: 0; }
.wp-block-navigation__container { list-style: none; display: flex; flex-wrap: wrap; gap: 1.25rem; margin: 0; padding: 0; }
.wp-block-query-pagination { display: flex; justify-content: space-between; align-items: center; gap: 1rem; margin: 2rem 0; }
.wp-block-query-pagination-numbers { display: flex; gap: 0.5rem; }
.wp-block-button__link { display: inline-block; padding: 0.65em 1.3em; text-decoration: none; border-radius: 4px; }
`)
	if len(bodyDecls) > 0 {
		out.WriteString("body { ")
		out.WriteString(strings.Join(bodyDecls, " "))
		out.WriteString(" }\n")
	}
	for _, r := range extraRules {
		out.WriteString(r)
		out.WriteByte('\n')
	}
	if len(utils) > 0 {
		out.WriteString(strings.Join(utils, "\n"))
		out.WriteByte('\n')
	}
	return out.String()
}
