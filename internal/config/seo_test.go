package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, raw string) (Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestSEODefaultsAndValidation(t *testing.T) {
	// Missing "seo" section defaults to auto.
	cfg, err := writeConfig(t, `{"site_name":"Wiki"}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SEO.Mode != SEOModeAuto {
		t.Fatalf("default seo.mode = %q, want auto", cfg.SEO.Mode)
	}
	cfg, err = writeConfig(t, `{"seo":{}}`)
	if err != nil || cfg.SEO.Mode != SEOModeAuto {
		t.Fatalf("empty seo: cfg=%+v err=%v", cfg.SEO, err)
	}

	cfg, err = writeConfig(t, `{"seo":{"mode":" manual ","title":"  My   Wiki  ","description":"  Some   text  ","keywords":[" Go ","go","Self Hosted"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SEO.Mode != SEOModeManual {
		t.Errorf("mode = %q", cfg.SEO.Mode)
	}
	if cfg.SEO.Title != "My Wiki" || cfg.SEO.Description != "Some text" {
		t.Errorf("normalized seo = %+v", cfg.SEO)
	}
	if strings.Join(cfg.SEO.Keywords, ",") != "go,self hosted" {
		t.Errorf("keywords normalization = %v", cfg.SEO.Keywords)
	}
}

func TestSEOInvalidRejected(t *testing.T) {
	cases := []string{
		`{"seo":{"mode":"sometimes"}}`,
		`{"seo":{"title":"` + strings.Repeat("a", MaxSEOTitleRunes+1) + `"}}`,
		`{"seo":{"description":"` + strings.Repeat("a", MaxSEODescriptionRunes+1) + `"}}`,
		`{"seo":{"title":"bad\nline"}}`,
		`{"seo":{"description":"bad\ttext"}}`,
		`{"seo":{"description":"bad\u0000null"}}`,
		`{"seo":{"keywords":["ok","bad\nkw"]}}`,
		`{"seo":{"keywords":["` + strings.Repeat("k", MaxSEOKeywordRunes+1) + `"]}}`,
		`{"seo":{"keywords":["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p"]}}`,
		`{"seo":{"keywords":"not-an-array"}}`,
	}
	for i, raw := range cases {
		if _, err := writeConfig(t, raw); err == nil {
			t.Errorf("case %d: expected error for %s", i, raw)
		} else if !strings.Contains(err.Error(), "seo") && !strings.Contains(err.Error(), "cannot unmarshal") {
			t.Errorf("case %d: error %q should mention seo or JSON type", i, err.Error())
		}
	}
}
