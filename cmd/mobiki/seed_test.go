package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/seed"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
	"github.com/worotyns/mobiki/web"
)

func writeTestConfig(t *testing.T, path, dataDir string) {
	t.Helper()
	cfg := map[string]string{
		"site_name":   "Seed Test",
		"base_url":    "http://localhost:8080",
		"data_dir":    dataDir,
		"listen_addr": ":0",
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	runErr := fn()
	os.Stdout = old
	_ = w.Close()
	out, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	return string(out), runErr
}

func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	old := os.Stderr
	os.Stderr = w
	runErr := fn()
	os.Stderr = old
	_ = w.Close()
	out, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	return string(out), runErr
}

func TestSeedCLIPolishAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfgPath := filepath.Join(dir, "config.json")
	writeTestConfig(t, cfgPath, dataDir)

	out, err := captureStdout(t, func() error {
		return run([]string{"seed", "-config", cfgPath, "-lang", "pl"})
	})
	if err != nil {
		t.Fatalf("seed pl: %v", err)
	}
	if !strings.Contains(out, "created  warunki") || !strings.Contains(out, "created  jak-korzystac") {
		t.Fatalf("seed output missing created pages:\n%s", out)
	}
	if !strings.Contains(out, "author "+seed.SystemAuthorID+": created") {
		t.Fatalf("seed output missing created author:\n%s", out)
	}
	if !strings.Contains(out, "summary: 2 created, 0 skipped") {
		t.Fatalf("seed output missing summary:\n%s", out)
	}

	authorFile := filepath.Join(dataDir, "authors", seed.SystemAuthorID+".json")
	if _, err := os.Stat(authorFile); err != nil {
		t.Fatalf("system author file: %v", err)
	}
	for _, path := range []string{"warunki", "jak-korzystac"} {
		mdPath := filepath.Join(dataDir, "pages", path, "revisions", "000001", "page.md")
		data, err := os.ReadFile(mdPath)
		if err != nil {
			t.Fatalf("read %s: %v", mdPath, err)
		}
		if strings.Contains(string(data), "<!-- block:") {
			t.Fatalf("%s contains block markers", mdPath)
		}
	}
	beforeWarunki, err := os.ReadFile(filepath.Join(dataDir, "pages", "warunki", "revisions", "000001", "page.md"))
	if err != nil {
		t.Fatal(err)
	}

	out2, err := captureStdout(t, func() error {
		return run([]string{"seed", "-config", cfgPath, "-lang", "pl"})
	})
	if err != nil {
		t.Fatalf("second seed pl: %v", err)
	}
	if !strings.Contains(out2, "skipped  warunki") || !strings.Contains(out2, "skipped  jak-korzystac") {
		t.Fatalf("second seed output missing skipped pages:\n%s", out2)
	}
	if !strings.Contains(out2, "summary: 0 created, 2 skipped") {
		t.Fatalf("second seed output missing summary:\n%s", out2)
	}
	revs, err := os.ReadDir(filepath.Join(dataDir, "pages", "warunki", "revisions"))
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("second run created revisions: %v", revs)
	}
	afterWarunki, err := os.ReadFile(filepath.Join(dataDir, "pages", "warunki", "revisions", "000001", "page.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeWarunki) != string(afterWarunki) {
		t.Fatal("second run changed existing page content")
	}
}

func TestSeedCLIEnglishAndAllWithDataOverride(t *testing.T) {
	dir := t.TempDir()
	missingCfg := filepath.Join(dir, "missing.json")
	defaultDataDir := filepath.Join(dir, "data-default")
	outDefault, err := captureStdout(t, func() error {
		return run([]string{"seed", "-config", missingCfg, "-data", defaultDataDir})
	})
	if err != nil {
		t.Fatalf("seed default: %v", err)
	}
	if !strings.Contains(outDefault, "seed en") || !strings.Contains(outDefault, "created  terms") ||
		!strings.Contains(outDefault, "created  how-to-use") {
		t.Fatalf("default seed output:\n%s", outDefault)
	}
	for _, path := range []string{"terms", "how-to-use"} {
		if _, err := os.Stat(filepath.Join(defaultDataDir, "pages", path, "revisions", "000001", "page.md")); err != nil {
			t.Errorf("missing default English page %s: %v", path, err)
		}
	}

	dataDir := filepath.Join(dir, "data-en")
	out, err := captureStdout(t, func() error {
		return run([]string{"seed", "-config", missingCfg, "-data", dataDir, "-lang", "en"})
	})
	if err != nil {
		t.Fatalf("seed en: %v", err)
	}
	if !strings.Contains(out, "created  terms") || !strings.Contains(out, "created  how-to-use") {
		t.Fatalf("seed en output:\n%s", out)
	}
	for _, path := range []string{"terms", "how-to-use"} {
		if _, err := os.Stat(filepath.Join(dataDir, "pages", path, "revisions", "000001", "page.md")); err != nil {
			t.Errorf("missing English page %s: %v", path, err)
		}
	}

	dataDirES := filepath.Join(dir, "data-es")
	outES, err := captureStdout(t, func() error {
		return run([]string{"seed", "-lang", "es", "-config", missingCfg, "-data", dataDirES})
	})
	if err != nil {
		t.Fatalf("seed es: %v", err)
	}
	if !strings.Contains(outES, "created  terminos") || !strings.Contains(outES, "created  como-usar") {
		t.Fatalf("seed es output:\n%s", outES)
	}
	for _, path := range []string{"terminos", "como-usar"} {
		if _, err := os.Stat(filepath.Join(dataDirES, "pages", path, "revisions", "000001", "page.md")); err != nil {
			t.Errorf("missing Spanish page %s: %v", path, err)
		}
	}

	dataDirAll := filepath.Join(dir, "data-all")
	outAll, err := captureStdout(t, func() error {
		return run([]string{"seed", "-lang", "all", "-config", missingCfg, "-data", dataDirAll})
	})
	if err != nil {
		t.Fatalf("seed all: %v", err)
	}
	if strings.Count(outAll, "summary: 2 created, 0 skipped") != 3 {
		t.Fatalf("seed all output:\n%s", outAll)
	}
	for _, path := range []string{"terms", "how-to-use", "warunki", "jak-korzystac", "terminos", "como-usar"} {
		if _, err := os.Stat(filepath.Join(dataDirAll, "pages", path, "revisions", "000001", "page.md")); err != nil {
			t.Errorf("missing page %s: %v", path, err)
		}
	}
}

func TestSeedCLIInvalidLanguageCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	missingCfg := filepath.Join(dir, "missing.json")
	_, err := captureStdout(t, func() error {
		return run([]string{"seed", "-lang", "de", "-config", missingCfg, "-data", dataDir})
	})
	if err == nil {
		t.Fatal("seed -lang de returned nil error")
	}
	if !strings.Contains(err.Error(), "invalid language") {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(dataDir); !os.IsNotExist(statErr) {
		t.Fatalf("invalid language created data dir: %v", statErr)
	}
}

func TestSeedCLIDryRunAndHelp(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	missingCfg := filepath.Join(dir, "missing.json")
	out, err := captureStdout(t, func() error {
		return run([]string{"seed", "-lang", "pl", "-dry-run", "-config", missingCfg, "-data", dataDir})
	})
	if err != nil {
		t.Fatalf("seed dry-run: %v", err)
	}
	if !strings.Contains(out, "would be created") || !strings.Contains(out, "create?  warunki") {
		t.Fatalf("dry-run output:\n%s", out)
	}
	if _, statErr := os.Stat(dataDir); !os.IsNotExist(statErr) {
		t.Fatalf("dry-run created data dir: %v", statErr)
	}

	helpOut, err := captureStderr(t, func() error {
		return run([]string{"seed", "-h"})
	})
	if err != nil {
		t.Fatalf("seed -h: %v", err)
	}
	for _, needle := range []string{"Usage: mobiki seed", "-lang", "en (default)", "pl", "es", "all", "-config", "-data", "-dry-run", seed.SystemAuthorID, "stopped"} {
		if !strings.Contains(helpOut, needle) {
			t.Errorf("seed help missing %q:\n%s", needle, helpOut)
		}
	}
}

func TestSeedCLIServerServesSeededPagesAndAuthor(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfgPath := filepath.Join(dir, "config.json")
	writeTestConfig(t, cfgPath, dataDir)

	_, err := captureStdout(t, func() error {
		return run([]string{"seed", "-config", cfgPath, "-lang", "all"})
	})
	if err != nil {
		t.Fatalf("seed all: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	pages, err := storage.NewPageStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := storage.NewDraftStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	assetStore, err := assets.NewStore(cfg.DataDir, cfg.MaxAssetBytes)
	if err != nil {
		t.Fatal(err)
	}
	authSvc, err := auth.NewService(auth.Config{
		DataDir:    cfg.DataDir,
		SiteName:   cfg.SiteName,
		BaseURL:    cfg.BaseURL,
		SessionTTL: cfg.SessionTTLDuration,
	})
	if err != nil {
		t.Fatal(err)
	}
	wikiSvc, err := wiki.New(cfg, pages, drafts, assetStore)
	if err != nil {
		t.Fatal(err)
	}
	if err := wikiSvc.Load(); err != nil {
		t.Fatal(err)
	}
	webSrv, err := web.New(cfg, wikiSvc, authSvc, assetStore)
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	handler := webSrv.Handler()

	for _, tc := range []struct {
		url  string
		want string
	}{
		{"/terms", "Terms and rules"},
		{"/how-to-use", "How to use the wiki"},
		{"/warunki", "Warunki i zasady"},
		{"/jak-korzystac", "Jak korzystać z wiki"},
		{"/terminos", "Términos y normas"},
		{"/como-usar", "Cómo usar la wiki"},
		{"/author/" + seed.SystemAuthorID, "Mobiki Team"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, body=%s", tc.url, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET %s body missing %q", tc.url, tc.want)
		}
	}
}
