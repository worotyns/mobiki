package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentationAvailableInEnglishPolishSpanish(t *testing.T) {
	root := filepath.Join("..")
	files := []string{
		"README.md", "README.pl.md", "README.es.md",
		"docs/README.md",
		"docs/en/BACKUP.md", "docs/pl/BACKUP.md", "docs/es/BACKUP.md",
		"docs/en/GIT_BACKUP.md", "docs/pl/GIT_BACKUP.md", "docs/es/GIT_BACKUP.md",
		"docs/en/OBJECT_STORAGE.md", "docs/pl/OBJECT_STORAGE.md", "docs/es/OBJECT_STORAGE.md",
		"docs/en/DEPLOYMENT.md", "docs/pl/DEPLOYMENT.md", "docs/es/DEPLOYMENT.md",
		"docs/en/SECURITY_AUDIT.md", "docs/pl/SECURITY_AUDIT.md", "docs/es/SECURITY_AUDIT.md",
		"examples/fly.io/README.md", "examples/fly.io/README.pl.md", "examples/fly.io/README.es.md",
	}
	for _, name := range files {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Errorf("missing documentation file %s: %v", name, err)
			continue
		}
		if len(strings.TrimSpace(string(content))) == 0 {
			t.Errorf("documentation file %s is empty", name)
		}
		if strings.Contains(string(content), "1.0 RC") || strings.Contains(string(content), "RC2") {
			t.Errorf("documentation file %s uses obsolete RC wording", name)
		}
	}

	switchers := map[string][]string{
		"README.md":                    {"README.pl.md", "README.es.md"},
		"README.pl.md":                 {"README.md", "README.es.md"},
		"README.es.md":                 {"README.md", "README.pl.md"},
		"examples/fly.io/README.md":    {"README.pl.md", "README.es.md"},
		"examples/fly.io/README.pl.md": {"README.md", "README.es.md"},
		"examples/fly.io/README.es.md": {"README.md", "README.pl.md"},
	}
	for name, targets := range switchers {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range targets {
			if !strings.Contains(string(content), "("+target+")") {
				t.Errorf("%s language switcher missing link to %s", name, target)
			}
		}
	}

	// READMEs must document config.lang and all seed languages, and must not
	// claim tables are unsupported anymore.
	for _, name := range []string{"README.md", "README.pl.md", "README.es.md"} {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(content)
		if !strings.Contains(text, "lang") {
			t.Errorf("%s does not document config.lang", name)
		}
		for _, seedLang := range []string{"pl", "es"} {
			if !strings.Contains(text, seedLang) {
				t.Errorf("%s does not mention seed language %q", name, seedLang)
			}
		}
		for _, stale := range []string{"docs/BACKUP.md", "docs/GIT_BACKUP.md", "docs/OBJECT_STORAGE.md", "docs/SECURITY_AUDIT.md", "There are no tables", "Nie ma tabel", "No hay tablas"} {
			if strings.Contains(text, stale) {
				t.Errorf("%s contains stale reference/text %q", name, stale)
			}
		}
		if strings.Contains(name, "README.pl.md") || strings.Contains(name, "README.es.md") {
			if strings.Contains(text, "make test") || strings.Contains(text, "make e2e") {
				t.Errorf("%s still references make instead of task", name)
			}
		}
	}

	// Every localized guide should link back to the docs index and stay inside
	// its own language folder for sibling guides.
	for _, lang := range []string{"en", "pl", "es"} {
		for _, doc := range []string{"BACKUP.md", "GIT_BACKUP.md", "OBJECT_STORAGE.md", "DEPLOYMENT.md", "SECURITY_AUDIT.md"} {
			content, err := os.ReadFile(filepath.Join(root, "docs", lang, doc))
			if err != nil {
				t.Fatal(err)
			}
			text := string(content)
			if strings.Contains(text, "docs/BACKUP.md") || strings.Contains(text, "docs/GIT_BACKUP.md") || strings.Contains(text, "docs/OBJECT_STORAGE.md") || strings.Contains(text, "docs/SECURITY_AUDIT.md") {
				t.Errorf("docs/%s/%s contains stale docs path", lang, doc)
			}
		}
	}

	// Config examples expose the UI language field.
	for _, name := range []string{"config.example.json", "config.docker.example.json"} {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), `"lang"`) {
			t.Errorf("%s does not include lang", name)
		}
	}
}
