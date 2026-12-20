// Package i18n loads the embedded Mobiki UI message catalogs and resolves
// translated labels with a per-key fallback chain: selected language -> default
// language (English) -> the key itself.
package i18n

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultLang is the canonical catalog language and the fallback language.
const DefaultLang = "en"

//go:embed locales/*.yaml
var localeFS embed.FS

// Bundle holds the loaded locale catalogs. It is safe for concurrent reads.
type Bundle struct {
	catalogs map[string]map[string]string
}

// New loads all embedded YAML catalogs from locales/*.yaml. The English catalog
// must exist and be non-empty; malformed YAML or non-string message values are
// rejected.
func New() (*Bundle, error) {
	return loadFS(localeFS, "locales")
}

func loadFS(fsys fs.FS, dir string) (*Bundle, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("i18n: read locales: %w", err)
	}
	catalogs := make(map[string]map[string]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		lang := strings.TrimSuffix(entry.Name(), ".yaml")
		data, err := fs.ReadFile(fsys, dir+"/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("i18n: read %s: %w", entry.Name(), err)
		}
		var catalog map[string]string
		if err := yaml.Unmarshal(data, &catalog); err != nil {
			return nil, fmt.Errorf("i18n: parse %s: %w", entry.Name(), err)
		}
		if catalog == nil {
			catalog = map[string]string{}
		}
		for key := range catalog {
			if strings.TrimSpace(key) == "" {
				return nil, fmt.Errorf("i18n: %s contains an empty key", entry.Name())
			}
		}
		catalogs[lang] = catalog
	}
	if len(catalogs[DefaultLang]) == 0 {
		return nil, fmt.Errorf("i18n: default catalog %q is missing or empty", DefaultLang)
	}
	return &Bundle{catalogs: catalogs}, nil
}

// NewFromMaps builds a bundle from in-memory catalogs. It is primarily useful
// in tests that need to exercise missing keys or custom fallback behavior.
func NewFromMaps(catalogs map[string]map[string]string) (*Bundle, error) {
	copied := make(map[string]map[string]string, len(catalogs))
	for lang, catalog := range catalogs {
		lang = normalizeLang(lang)
		if catalog == nil {
			catalog = map[string]string{}
		}
		copied[lang] = catalog
	}
	if len(copied[DefaultLang]) == 0 {
		return nil, fmt.Errorf("i18n: default catalog %q is missing or empty", DefaultLang)
	}
	return &Bundle{catalogs: copied}, nil
}

func normalizeLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return DefaultLang
	}
	return lang
}

// DefaultLang returns the fallback language code.
func (b *Bundle) DefaultLang() string { return DefaultLang }

// Languages returns the loaded language codes in sorted order.
func (b *Bundle) Languages() []string {
	if b == nil {
		return nil
	}
	out := make([]string, 0, len(b.catalogs))
	for lang := range b.catalogs {
		out = append(out, lang)
	}
	sort.Strings(out)
	return out
}

// Has reports whether key has a translation in the selected language (the
// English fallback is not consulted).
func (b *Bundle) Has(lang, key string) bool {
	if b == nil {
		return false
	}
	_, ok := b.catalogs[normalizeLang(lang)][key]
	return ok
}

// HasEffective reports whether key resolves in the selected language or in the
// default fallback catalog.
func (b *Bundle) HasEffective(lang, key string) bool {
	if b == nil {
		return false
	}
	if _, ok := b.catalogs[normalizeLang(lang)][key]; ok {
		return true
	}
	_, ok := b.catalogs[DefaultLang][key]
	return ok
}

// Keys returns the keys defined for lang in sorted order.
func (b *Bundle) Keys(lang string) []string {
	if b == nil {
		return nil
	}
	catalog := b.catalogs[normalizeLang(lang)]
	out := make([]string, 0, len(catalog))
	for key := range catalog {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// T returns the translated message for key in lang, interpolating args with
// fmt.Sprintf when args are provided. Lookup falls back per key to English and
// then to the key itself. Formatting is panic-safe: on malformed format strings
// or arguments the raw template is returned unchanged.
func (b *Bundle) T(lang, key string, args ...any) string {
	tmpl, found := key, false
	if b != nil {
		if catalog := b.catalogs[normalizeLang(lang)]; catalog != nil {
			if value, ok := catalog[key]; ok {
				tmpl, found = value, true
			} else if fallback, ok := b.catalogs[DefaultLang][key]; ok {
				tmpl, found = fallback, true
			}
		} else if fallback, ok := b.catalogs[DefaultLang][key]; ok {
			tmpl, found = fallback, true
		}
	}
	if len(args) == 0 || !found {
		return tmpl
	}
	return safeSprintf(tmpl, args...)
}

func safeSprintf(tmpl string, args ...any) (out string) {
	defer func() {
		if recover() != nil {
			out = tmpl
		}
	}()
	return fmt.Sprintf(tmpl, args...)
}

// Dict returns a flat map for all keys (in the default catalog) with the given
// prefix, resolved for lang with per-key English fallback. It is used to embed
// client-side labels as JSON.
func (b *Bundle) Dict(lang, prefix string) map[string]string {
	out := map[string]string{}
	if b == nil {
		return out
	}
	lang = normalizeLang(lang)
	primary := b.catalogs[lang]
	fallback := b.catalogs[DefaultLang]
	for key := range fallback {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if value, ok := primary[key]; ok {
			out[key] = value
		} else {
			out[key] = fallback[key]
		}
	}
	// Include keys that exist only in the selected catalog as well.
	for key, value := range primary {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, ok := out[key]; !ok {
			out[key] = value
		}
	}
	return out
}

// Plural resolves a count label using a small set of language-aware plural
// forms stored under base + "_one", base + "_few" and base + "_many". English
// and Spanish use one/many; Polish uses one/few/many.
func (b *Bundle) Plural(lang, base string, n int) string {
	form := pluralForm(lang, n)
	key := base + "_" + form
	if b != nil && b.Has(normalizeLang(lang), key) {
		return b.T(lang, key, n)
	}
	if b != nil && b.Has(DefaultLang, key) {
		return b.T(DefaultLang, key, n)
	}
	return b.T(lang, base+"_many", n)
}

func pluralForm(lang string, n int) string {
	switch normalizeLang(lang) {
	case "pl":
		if n == 1 {
			return "one"
		}
		mod10 := n % 10
		mod100 := n % 100
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return "few"
		}
		return "many"
	case "es":
		if n == 1 {
			return "one"
		}
		return "many"
	default:
		if n == 1 {
			return "one"
		}
		return "many"
	}
}
