package i18n

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	moMagicLE uint32 = 0x950412de
	moMagicBE uint32 = 0xde120495
)

// Catalog stores loaded translations for a single text domain.
// Keys use GNU gettext conventions: "msgid" or "context\x04msgid".
// Values for plural entries are NUL-separated forms ("singular\x00plural").
type Catalog struct {
	Domain  string
	Entries map[string]string
}

// ParseMO parses a GNU gettext binary .mo file (both little-endian and big-endian).
func ParseMO(domain string, data []byte) (*Catalog, error) {
	if len(data) < 28 {
		return nil, fmt.Errorf("i18n: .mo data too short (%d bytes)", len(data))
	}
	var bo binary.ByteOrder
	magicLE := binary.LittleEndian.Uint32(data[0:4])
	switch magicLE {
	case moMagicLE:
		bo = binary.LittleEndian
	case moMagicBE:
		bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("i18n: invalid .mo magic 0x%08x", magicLE)
	}

	numStrings := int(bo.Uint32(data[8:12]))
	origOff := int(bo.Uint32(data[12:16]))
	transOff := int(bo.Uint32(data[16:20]))

	if origOff < 0 || transOff < 0 || origOff+numStrings*8 > len(data) || transOff+numStrings*8 > len(data) {
		return nil, fmt.Errorf("i18n: corrupt .mo offset table")
	}

	entries := make(map[string]string, numStrings)
	for i := 0; i < numStrings; i++ {
		oLen := int(bo.Uint32(data[origOff+i*8 : origOff+i*8+4]))
		oPos := int(bo.Uint32(data[origOff+i*8+4 : origOff+i*8+8]))
		tLen := int(bo.Uint32(data[transOff+i*8 : transOff+i*8+4]))
		tPos := int(bo.Uint32(data[transOff+i*8+4 : transOff+i*8+8]))
		if oPos < 0 || oPos+oLen > len(data) || tPos < 0 || tPos+tLen > len(data) {
			continue
		}
		orig := string(data[oPos : oPos+oLen])
		trans := string(data[tPos : tPos+tLen])
		if orig == "" {
			continue // metadata header
		}
		// For plural entries, index by singular key ("singular" or "ctx\x04singular")
		key := orig
		if nul := strings.IndexByte(orig, 0); nul >= 0 {
			key = orig[:nul]
		}
		entries[key] = trans
	}
	return &Catalog{Domain: domain, Entries: entries}, nil
}

// BuildMO serializes a key->value translation map into a valid GNU gettext little-endian .mo binary.
// Useful for generating real .mo test fixtures and exporting catalogs.
func BuildMO(entries map[string]string) []byte {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	// Deterministic sorted order
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	n := len(keys)
	origTableOff := 28
	transTableOff := origTableOff + n*8
	strOff := transTableOff + n*8

	var origBuf, transBuf []byte
	origMeta := make([][2]uint32, n)
	transMeta := make([][2]uint32, n)
	cur := uint32(strOff)
	for i, k := range keys {
		origMeta[i] = [2]uint32{uint32(len(k)), cur}
		origBuf = append(origBuf, []byte(k)...)
		origBuf = append(origBuf, 0)
		cur += uint32(len(k)) + 1
	}
	for i, k := range keys {
		v := entries[k]
		transMeta[i] = [2]uint32{uint32(len(v)), cur}
		transBuf = append(transBuf, []byte(v)...)
		transBuf = append(transBuf, 0)
		cur += uint32(len(v)) + 1
	}

	out := make([]byte, int(cur))
	binary.LittleEndian.PutUint32(out[0:4], moMagicLE)
	binary.LittleEndian.PutUint32(out[4:8], 0)
	binary.LittleEndian.PutUint32(out[8:12], uint32(n))
	binary.LittleEndian.PutUint32(out[12:16], uint32(origTableOff))
	binary.LittleEndian.PutUint32(out[16:20], uint32(transTableOff))
	binary.LittleEndian.PutUint32(out[20:24], 0)
	binary.LittleEndian.PutUint32(out[24:28], 0)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(out[origTableOff+i*8:], origMeta[i][0])
		binary.LittleEndian.PutUint32(out[origTableOff+i*8+4:], origMeta[i][1])
		binary.LittleEndian.PutUint32(out[transTableOff+i*8:], transMeta[i][0])
		binary.LittleEndian.PutUint32(out[transTableOff+i*8+4:], transMeta[i][1])
	}
	copy(out[strOff:], origBuf)
	copy(out[strOff+len(origBuf):], transBuf)
	return out
}

var l10nPairRe = regexp.MustCompile(`'((?:\\.|[^'\\])*)'\s*=>\s*'((?:\\.|[^'\\])*)'`)

// ParseL10nPHP parses WordPress 6.5+ performant .l10n.php translation files natively in Go.
func ParseL10nPHP(domain string, src string) (*Catalog, error) {
	idx := strings.Index(src, "'messages'")
	if idx < 0 {
		idx = strings.Index(src, `"messages"`)
	}
	body := src
	if idx >= 0 {
		body = src[idx:]
	}
	entries := make(map[string]string)
	for _, m := range l10nPairRe.FindAllStringSubmatch(body, -1) {
		k := unescapePHPSingleQuoted(m[1])
		v := unescapePHPSingleQuoted(m[2])
		if k == "messages" {
			continue
		}
		if nul := strings.IndexByte(k, 0); nul >= 0 {
			k = k[:nul]
		}
		entries[k] = v
	}
	return &Catalog{Domain: domain, Entries: entries}, nil
}

func unescapePHPSingleQuoted(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\'`, `'`), `\\`, `\`)
}

// Manager holds loaded WordPress text domains and executes fast O(1) translations.
type Manager struct {
	mu      sync.RWMutex
	domains map[string]*Catalog
}

// NewManager creates an empty i18n Manager.
func NewManager() *Manager {
	return &Manager{domains: make(map[string]*Catalog)}
}

// LoadMOBytes parses a .mo byte slice and registers it under domain.
func (m *Manager) LoadMOBytes(domain string, data []byte) error {
	cat, err := ParseMO(domain, data)
	if err != nil {
		return err
	}
	m.mergeCatalog(domain, cat)
	return nil
}

// LoadL10nPHPString parses a WP 6.5+ .l10n.php string and registers it under domain.
func (m *Manager) LoadL10nPHPString(domain, src string) error {
	cat, err := ParseL10nPHP(domain, src)
	if err != nil {
		return err
	}
	m.mergeCatalog(domain, cat)
	return nil
}

// LoadFile loads either a .l10n.php or .mo translation file into domain.
func (m *Manager) LoadFile(domain, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.HasSuffix(path, ".l10n.php") {
		return m.LoadL10nPHPString(domain, string(raw))
	}
	return m.LoadMOBytes(domain, raw)
}

// LoadTextDomain searches standard WordPress language paths for {domain}-{locale}.l10n.php or .mo.
func (m *Manager) LoadTextDomain(domain, searchDir, locale string) bool {
	if domain == "" || locale == "" {
		return false
	}
	candidates := []string{}
	if searchDir != "" {
		candidates = append(candidates,
			filepath.Join(searchDir, domain+"-"+locale+".l10n.php"),
			filepath.Join(searchDir, domain+"-"+locale+".mo"),
			filepath.Join(searchDir, locale+".l10n.php"),
			filepath.Join(searchDir, locale+".mo"),
		)
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if err := m.LoadFile(domain, p); err == nil {
				return true
			}
		}
	}
	return false
}

func (m *Manager) mergeCatalog(domain string, cat *Catalog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.domains[domain] == nil {
		m.domains[domain] = cat
		return
	}
	for k, v := range cat.Entries {
		m.domains[domain].Entries[k] = v
	}
}

// DumpDomain returns a flat copy of all entries in domain for zero-IPC seeding into SliceVM.
func (m *Manager) DumpDomain(domain string) map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cat := m.domains[domain]
	if cat == nil {
		return nil
	}
	out := make(map[string]string, len(cat.Entries))
	for k, v := range cat.Entries {
		out[k] = v
	}
	return out
}

// Translate mimics __($text, $domain).
func (m *Manager) Translate(domain, text string) string {
	m.mu.RLock()
	cat := m.domains[domain]
	m.mu.RUnlock()
	if cat == nil {
		return text
	}
	if v, ok := cat.Entries[text]; ok && v != "" {
		if nul := strings.IndexByte(v, 0); nul >= 0 {
			return v[:nul]
		}
		return v
	}
	return text
}

// TranslateWithContext mimics _x($text, $context, $domain).
func (m *Manager) TranslateWithContext(domain, text, ctxStr string) string {
	m.mu.RLock()
	cat := m.domains[domain]
	m.mu.RUnlock()
	if cat == nil {
		return text
	}
	if v, ok := cat.Entries[ctxStr+"\x04"+text]; ok && v != "" {
		return v
	}
	return text
}

// TranslatePlural mimics _n($single, $plural, $number, $domain).
func (m *Manager) TranslatePlural(domain, single, plural string, n int) string {
	m.mu.RLock()
	cat := m.domains[domain]
	m.mu.RUnlock()
	idx := 1
	if n == 1 {
		idx = 0
	}
	if cat != nil {
		if v, ok := cat.Entries[single]; ok && v != "" {
			forms := strings.Split(v, "\x00")
			if idx < len(forms) && forms[idx] != "" {
				return forms[idx]
			}
			return forms[0]
		}
	}
	if n == 1 {
		return single
	}
	return plural
}

// IsRTL reports whether the given WordPress locale is right-to-left.
func IsRTL(locale string) bool {
	l := strings.ToLower(strings.TrimSpace(locale))
	for _, pref := range []string{"he", "ar", "fa", "ur", "yi", "ps", "ckb", "dv"} {
		if l == pref || strings.HasPrefix(l, pref+"_") || strings.HasPrefix(l, pref+"-") {
			return true
		}
	}
	return false
}
