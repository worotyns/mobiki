package i18n

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func TestNewLoadsEmbeddedCatalogs(t *testing.T) {
	b, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if b.DefaultLang() != DefaultLang {
		t.Fatalf("DefaultLang = %q, want %q", b.DefaultLang(), DefaultLang)
	}
	langs := b.Languages()
	if len(langs) != 3 {
		t.Fatalf("Languages = %v, want en, pl, es", langs)
	}
	for _, lang := range []string{"en", "pl", "es"} {
		if len(b.Keys(lang)) == 0 {
			t.Errorf("catalog %q has no keys", lang)
		}
	}
	if got := b.T("en", "auth.sign_in"); got != "Sign in" {
		t.Errorf("en auth.sign_in = %q", got)
	}
	if got := b.T("pl", "auth.sign_in"); got != "Zaloguj się" {
		t.Errorf("pl auth.sign_in = %q", got)
	}
	if got := b.T("es", "auth.sign_in"); got != "Iniciar sesión" {
		t.Errorf("es auth.sign_in = %q", got)
	}
}

func TestCatalogsCoverCanonicalEnglishKeys(t *testing.T) {
	b, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	en := b.Keys("en")
	if len(en) == 0 {
		t.Fatal("empty English catalog")
	}
	for _, lang := range []string{"pl", "es"} {
		keys := b.Keys(lang)
		set := make(map[string]bool, len(keys))
		for _, key := range keys {
			set[key] = true
			if !b.Has(lang, key) {
				t.Errorf("Has(%q, %q) = false", lang, key)
			}
			if strings.TrimSpace(b.T(lang, key)) == "" {
				t.Errorf("%s.%s is empty", lang, key)
			}
		}
		for _, key := range en {
			if !set[key] {
				t.Errorf("%s missing canonical key %q", lang, key)
			}
		}
		for _, key := range keys {
			if !b.Has("en", key) {
				t.Errorf("%s has extra key %q not present in en", lang, key)
			}
		}
	}
	for _, key := range en {
		if strings.TrimSpace(b.T("en", key)) == "" {
			t.Errorf("en.%s is empty", key)
		}
	}
}

func TestFallbackPerKeyAndDefaultLanguage(t *testing.T) {
	b, err := NewFromMaps(map[string]map[string]string{
		"en": {"a": "English A", "b": "English B %s", "count_one": "%d item", "count_many": "%d items"},
		"pl": {"a": "Polskie A", "count_one": "%d element", "count_few": "%d elementy", "count_many": "%d elementów"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.T("pl", "a"); got != "Polskie A" {
		t.Errorf("pl a = %q", got)
	}
	if got := b.T("pl", "b", "x"); got != "English B x" {
		t.Errorf("pl fallback b = %q", got)
	}
	if got := b.T("es", "a"); got != "English A" {
		t.Errorf("es fallback a = %q", got)
	}
	if got := b.T("", "a"); got != "English A" {
		t.Errorf("empty lang fallback = %q", got)
	}
	if got := b.T("xx", "a"); got != "English A" {
		t.Errorf("unknown lang fallback = %q", got)
	}
	if got := b.T("pl", "missing.key"); got != "missing.key" {
		t.Errorf("missing key = %q, want key itself", got)
	}
	if !b.Has("pl", "a") || b.Has("pl", "b") {
		t.Errorf("Has should reflect only selected catalog")
	}
	if !b.HasEffective("pl", "b") || b.HasEffective("pl", "missing.key") {
		t.Errorf("HasEffective fallback mismatch")
	}
	if _, err := NewFromMaps(map[string]map[string]string{"pl": {"a": "A"}}); err == nil {
		t.Fatal("NewFromMaps accepted missing English catalog")
	}
}

func TestInterpolationIsSafeAndNeverPanics(t *testing.T) {
	b, err := NewFromMaps(map[string]map[string]string{
		"en": {
			"greeting":   "Hello %s",
			"number":     "Count %d",
			"badformat":  "%!s %d %",
			"html":       "Value: %s",
			"onlyString": "Name %s",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.T("en", "greeting", "World"); got != "Hello World" {
		t.Errorf("greeting = %q", got)
	}
	if got := b.T("en", "number", 42); got != "Count 42" {
		t.Errorf("number = %q", got)
	}
	// Wrong argument types produce a formatted value, never a panic.
	_ = b.T("en", "number", "not-a-number")
	_ = b.T("en", "greeting", 123, "extra")
	_ = b.T("en", "badformat")
	_ = b.T("en", "badformat", "x")
	// Hostile data stays literal; templates escape it at render time.
	payload := `<script>alert("x")</script> & "quoted"`
	if got := b.T("en", "html", payload); !strings.Contains(got, payload) {
		t.Errorf("interpolation changed payload: %q", got)
	}
	if got := b.T("en", "missing", "arg"); got != "missing" {
		t.Errorf("missing key with args = %q", got)
	}
}

func TestPluralForms(t *testing.T) {
	b, err := New()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		lang string
		n    int
		key  string
		want string
	}{
		{"en", 1, "common.pages", "1 page"},
		{"en", 2, "common.pages", "2 pages"},
		{"pl", 1, "common.pages", "1 strona"},
		{"pl", 2, "common.pages", "2 strony"},
		{"pl", 5, "common.pages", "5 stron"},
		{"pl", 12, "common.pages", "12 stron"},
		{"pl", 22, "common.pages", "22 strony"},
		{"es", 1, "common.pages", "1 página"},
		{"es", 3, "common.pages", "3 páginas"},
		{"en", 1, "common.results", "1 result"},
		{"en", 2, "common.results", "2 results"},
	}
	for _, tc := range cases {
		if got := b.Plural(tc.lang, tc.key, tc.n); got != tc.want {
			t.Errorf("Plural(%q,%q,%d) = %q, want %q", tc.lang, tc.key, tc.n, got, tc.want)
		}
	}
}

func TestDictFiltersPrefixAndFallsBack(t *testing.T) {
	b, err := NewFromMaps(map[string]map[string]string{
		"en": {"js.a": "A", "js.b": "B", "other": "O"},
		"pl": {"js.a": "PL A"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dict := b.Dict("pl", "js.")
	if len(dict) != 2 || dict["js.a"] != "PL A" || dict["js.b"] != "B" {
		t.Fatalf("Dict = %#v", dict)
	}
	if _, ok := dict["other"]; ok {
		t.Fatalf("Dict included non-matching key: %#v", dict)
	}
}

func TestLoadFSRejectsMalformedCatalogs(t *testing.T) {
	cases := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{
			name: "missing en",
			fsys: fstest.MapFS{"locales/pl.yaml": {Data: []byte("a: \"A\"\n")}},
			want: "default catalog",
		},
		{
			name: "bad yaml",
			fsys: fstest.MapFS{"locales/en.yaml": {Data: []byte("a: [unterminated\n")}},
			want: "parse en.yaml",
		},
		{
			name: "non-string value",
			fsys: fstest.MapFS{"locales/en.yaml": {Data: []byte("a:\n  nested: value\n")}},
			want: "parse en.yaml",
		},
		{
			name: "empty key",
			fsys: fstest.MapFS{"locales/en.yaml": {Data: []byte("\"\": \"x\"\n")}},
			want: "empty key",
		},
	}
	for _, tc := range cases {
		_, err := loadFS(tc.fsys, "locales")
		if err == nil {
			t.Errorf("%s: loadFS succeeded", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", tc.name, err, tc.want)
		}
	}
	if _, err := NewFromMaps(nil); err == nil || !errors.Is(err, err) {
		t.Fatal("NewFromMaps(nil) unexpectedly succeeded")
	}
}
