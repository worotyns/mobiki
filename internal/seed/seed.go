// Package seed embeds and publishes Mobiki's starter pages.
//
// Seed pages are clean Markdown with no block markers; block IDs are assigned
// deterministically by the normal draft/publish pipeline. Publishing is
// idempotent and never overwrites existing pages, user drafts, or existing
// authors.
package seed

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

const (
	// SystemAuthorID is the deterministic author that owns seed pages. It has
	// no passkeys and therefore cannot be used to sign in.
	SystemAuthorID = "author-mobiki"
	// SystemAuthorName is the display name of the system seed author.
	SystemAuthorName = "Mobiki Team"

	// LangEN, LangPL, and LangES are the supported seed languages. LangAll
	// expands to all languages in CLI usage.
	LangEN      = "en"
	LangPL      = "pl"
	LangES      = "es"
	LangAll     = "all"
	LangDefault = LangEN

	// Result and author statuses reported by Apply.
	StatusCreated     = "created"
	StatusSkipped     = "skipped"
	StatusWouldCreate = "would_create"

	AuthorStatusCreated     = "created"
	AuthorStatusExists      = "exists"
	AuthorStatusWouldCreate = "would_create"

	// Skip reasons reported in Result.Reason.
	SkipReasonExists = "page already exists"
	SkipReasonDraft  = "draft already exists for this path"
)

//go:embed content/en/*.md content/pl/*.md content/es/*.md
var contentFS embed.FS

type pageSpec struct {
	path  string
	title string
	tags  []string
	file  string
}

var catalogs = map[string][]pageSpec{
	LangPL: {
		{
			path:  "warunki",
			title: "Warunki i zasady",
			tags:  []string{"meta"},
			file:  "content/pl/warunki.md",
		},
		{
			path:  "jak-korzystac",
			title: "Jak korzystać z wiki",
			tags:  []string{"meta"},
			file:  "content/pl/jak-korzystac.md",
		},
	},
	LangEN: {
		{
			path:  "terms",
			title: "Terms and rules",
			tags:  []string{"meta"},
			file:  "content/en/terms.md",
		},
		{
			path:  "how-to-use",
			title: "How to use the wiki",
			tags:  []string{"meta"},
			file:  "content/en/how-to-use.md",
		},
	},
	LangES: {
		{
			path:  "terminos",
			title: "Términos y normas",
			tags:  []string{"meta"},
			file:  "content/es/terminos.md",
		},
		{
			path:  "como-usar",
			title: "Cómo usar la wiki",
			tags:  []string{"meta"},
			file:  "content/es/como-usar.md",
		},
	},
}

// Page is one embedded seed page.
type Page struct {
	Path    string   `json:"path"`
	Title   string   `json:"title"`
	Tags    []string `json:"tags,omitempty"`
	Content string   `json:"-"`
}

// Options configures Apply.
type Options struct {
	// DataDir is the Mobiki data directory (same value as config.data_dir).
	DataDir string
	// Lang selects the seed language: "en", "pl", or "es" (not "all"; expand
	// it with ExpandLanguages).
	Lang string
	// DryRun reports what would change without creating authors or pages.
	DryRun bool
	// Now injects a clock for the system author's created_at (tests).
	Now func() time.Time
}

// Result describes what happened to one seed page.
type Result struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	Revision int    `json:"revision,omitempty"`
	PageID   string `json:"page_id,omitempty"`
}

// Report summarizes a seed run.
type Report struct {
	Lang         string   `json:"lang"`
	AuthorID     string   `json:"author_id"`
	AuthorStatus string   `json:"author_status"`
	DryRun       bool     `json:"dry_run"`
	Results      []Result `json:"results"`
}

// Created returns the number of pages created in this run.
func (r *Report) Created() int { return r.countStatus(StatusCreated) }

// Skipped returns the number of pages skipped in this run.
func (r *Report) Skipped() int { return r.countStatus(StatusSkipped) }

// WouldCreate returns the number of pages that would be created in a dry run.
func (r *Report) WouldCreate() int { return r.countStatus(StatusWouldCreate) }

func (r *Report) countStatus(status string) int {
	if r == nil {
		return 0
	}
	n := 0
	for _, res := range r.Results {
		if res.Status == status {
			n++
		}
	}
	return n
}

// SupportedLanguages returns the languages accepted by Pages and Apply.
func SupportedLanguages() []string {
	return []string{LangEN, LangPL, LangES}
}

// DefaultLanguage returns the language used when the CLI language flag is omitted.
func DefaultLanguage() string {
	return LangDefault
}

// ExpandLanguages parses a CLI language selector: "en", "pl", "es", or "all".
func ExpandLanguages(raw string) ([]string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case LangPL:
		return []string{LangPL}, nil
	case LangEN:
		return []string{LangEN}, nil
	case LangES:
		return []string{LangES}, nil
	case LangAll:
		return []string{LangEN, LangPL, LangES}, nil
	default:
		return nil, fmt.Errorf("invalid language %q: expected %s, %s, %s, or %s", raw, LangEN, LangPL, LangES, LangAll)
	}
}

func normalizeLang(raw string) (string, error) {
	lang := strings.ToLower(strings.TrimSpace(raw))
	switch lang {
	case LangPL, LangEN, LangES:
		return lang, nil
	case LangAll:
		return "", fmt.Errorf("language %q expands to multiple languages; pass %s, %s, or %s to Pages/Apply", raw, LangEN, LangPL, LangES)
	default:
		return "", fmt.Errorf("unsupported seed language %q: expected %s, %s, or %s", raw, LangEN, LangPL, LangES)
	}
}

// Pages returns the embedded starter pages for lang ("en", "pl", or "es").
func Pages(lang string) ([]Page, error) {
	norm, err := normalizeLang(lang)
	if err != nil {
		return nil, err
	}
	specs := catalogs[norm]
	pages := make([]Page, 0, len(specs))
	for _, spec := range specs {
		content, err := contentFS.ReadFile(spec.file)
		if err != nil {
			return nil, fmt.Errorf("read embedded seed page %s: %w", spec.file, err)
		}
		if len(content) == 0 {
			return nil, fmt.Errorf("embedded seed page %s is empty", spec.file)
		}
		normPath, err := fsutil.NormalizePagePath(spec.path)
		if err != nil {
			return nil, fmt.Errorf("invalid seed page path %q: %w", spec.path, err)
		}
		pages = append(pages, Page{
			Path:    normPath,
			Title:   spec.title,
			Tags:    append([]string(nil), spec.tags...),
			Content: string(content),
		})
	}
	return pages, nil
}

// Apply publishes the embedded pages for opts.Lang through the wiki service.
//
// Existing pages (and paths that already have an unpublished draft) are skipped
// and never modified. The deterministic system author is created only if its
// file does not exist. When opts.DryRun is true no files are written and svc
// may be nil (existence is then checked directly on disk).
func Apply(ctx context.Context, svc *wiki.Service, opts Options) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("seed: data_dir is required")
	}
	if !opts.DryRun && svc == nil {
		return nil, errors.New("seed: wiki service is required")
	}
	lang, err := normalizeLang(opts.Lang)
	if err != nil {
		return nil, err
	}
	pages, err := Pages(lang)
	if err != nil {
		return nil, err
	}

	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}

	report := &Report{
		Lang:     lang,
		AuthorID: SystemAuthorID,
		DryRun:   opts.DryRun,
		Results:  make([]Result, 0, len(pages)),
	}

	authorExists, err := pathExists(authorFilePath(opts.DataDir))
	if err != nil {
		return nil, fmt.Errorf("seed: check system author: %w", err)
	}
	switch {
	case authorExists:
		report.AuthorStatus = AuthorStatusExists
	case opts.DryRun:
		report.AuthorStatus = AuthorStatusWouldCreate
	default:
		created, err := ensureSystemAuthor(opts.DataDir, now())
		if err != nil {
			return nil, fmt.Errorf("seed: create system author %s: %w", SystemAuthorID, err)
		}
		if created {
			report.AuthorStatus = AuthorStatusCreated
		} else {
			report.AuthorStatus = AuthorStatusExists
		}
	}

	for _, page := range pages {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		res, err := applyPage(ctx, svc, opts, page)
		if err != nil {
			return report, err
		}
		report.Results = append(report.Results, res)
	}
	return report, nil
}

func applyPage(ctx context.Context, svc *wiki.Service, opts Options, page Page) (Result, error) {
	res := Result{Path: page.Path, Title: page.Title}

	exists, err := pageExists(svc, opts.DataDir, page.Path)
	if err != nil {
		return res, fmt.Errorf("seed: check page %q: %w", page.Path, err)
	}
	if exists {
		res.Status = StatusSkipped
		res.Reason = SkipReasonExists
		return res, nil
	}

	hasDraft, err := hasDraftForPath(opts.DataDir, page.Path)
	if err != nil {
		return res, fmt.Errorf("seed: check drafts for %q: %w", page.Path, err)
	}
	if hasDraft {
		res.Status = StatusSkipped
		res.Reason = SkipReasonDraft
		return res, nil
	}

	if opts.DryRun {
		res.Status = StatusWouldCreate
		return res, nil
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}

	sess, err := svc.StartNewPage(page.Path, SystemAuthorID, page.Title)
	if err != nil {
		if errors.Is(err, wiki.ErrPageExists) {
			res.Status = StatusSkipped
			res.Reason = SkipReasonExists
			return res, nil
		}
		return res, fmt.Errorf("seed: start page %q: %w", page.Path, err)
	}

	cleanup := func() {
		if ds, derr := storage.NewDraftStore(opts.DataDir); derr == nil {
			_ = ds.DeleteDraft(sess.PageID)
		}
		_ = svc.ReleaseLock(sess.PageID, sess.LockToken)
	}

	draft, _, err := svc.SaveDraft(SystemAuthorID, sess.PageID, sess.LockToken, sess.DraftVersion, page.Title, page.Tags, page.Content)
	if err != nil {
		cleanup()
		return res, fmt.Errorf("seed: save draft for %q: %w", page.Path, err)
	}
	published, err := svc.Publish(SystemAuthorID, sess.PageID, sess.LockToken, 0, draft.DraftVersion, draft.Title, draft.Tags, draft.Content)
	if err != nil {
		cleanup()
		return res, fmt.Errorf("seed: publish %q: %w", page.Path, err)
	}

	res.Status = StatusCreated
	res.Revision = published.Revision
	res.PageID = published.PageID
	return res, nil
}

func pageExists(svc *wiki.Service, dataDir, pagePath string) (bool, error) {
	if svc != nil {
		exists, err := svc.PageExists(pagePath)
		if err != nil {
			if exists {
				return true, fmt.Errorf("existing page data is corrupt: %w", err)
			}
			return false, err
		}
		return exists, nil
	}
	if _, err := fsutil.NormalizePagePath(pagePath); err != nil {
		return false, err
	}
	dir := filepath.Join(dataDir, "pages", filepath.FromSlash(pagePath))
	for _, name := range []string{"current.json", "revisions"} {
		ok, err := pathExists(filepath.Join(dir, name))
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func hasDraftForPath(dataDir, normPath string) (bool, error) {
	draftsDir := filepath.Join(dataDir, "drafts")
	entries, err := os.ReadDir(draftsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(draftsDir, name))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return false, err
		}
		var draft model.Draft
		if err := json.Unmarshal(data, &draft); err != nil {
			continue
		}
		if draft.Path == normPath {
			return true, nil
		}
	}
	return false, nil
}

func authorFilePath(dataDir string) string {
	return filepath.Join(dataDir, "authors", SystemAuthorID+".json")
}

func pathExists(path string) (bool, error) {
	if _, err := os.Lstat(path); err == nil {
		return true, nil
	} else if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else {
		return false, err
	}
}

// ensureSystemAuthor creates authors/author-mobiki.json atomically if and only
// if it does not exist. Existing files are never overwritten.
func ensureSystemAuthor(dataDir string, now time.Time) (bool, error) {
	dir := filepath.Join(dataDir, "authors")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("create authors directory: %w", err)
	}
	if fi, err := os.Lstat(dir); err != nil {
		return false, fmt.Errorf("stat authors directory: %w", err)
	} else if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false, errors.New("authors directory is not a safe directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return false, fmt.Errorf("chmod authors directory: %w", err)
	}
	path := authorFilePath(dataDir)
	if exists, err := pathExists(path); err != nil {
		return false, err
	} else if exists {
		return false, nil
	}

	author := auth.Author{
		SchemaVersion: auth.AuthorSchemaVersion,
		AuthorID:      SystemAuthorID,
		DisplayName:   SystemAuthorName,
		CreatedAt:     now.UTC(),
		Credentials:   []webauthn.Credential{},
	}
	data, err := json.MarshalIndent(author, "", "  ")
	if err != nil {
		return false, fmt.Errorf("encode author: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return false, fmt.Errorf("create temporary author file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	// os.Link atomically creates the destination only if it does not exist, so
	// a concurrent or pre-existing author file is never overwritten.
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("link author file: %w", err)
	}
	cleanup = false
	_ = os.Remove(tmpName)
	if err := fsutil.SyncDir(dir); err != nil {
		return true, fmt.Errorf("sync authors directory: %w", err)
	}
	return true, nil
}
