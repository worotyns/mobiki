package seed

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

type testEnv struct {
	t      *testing.T
	dir    string
	cfg    config.Config
	pages  *storage.PageStore
	drafts *storage.DraftStore
	assets *assets.Store
	svc    *wiki.Service
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	if err := config.InitDataDir(dir); err != nil {
		t.Fatalf("InitDataDir: %v", err)
	}
	env := &testEnv{t: t, dir: dir, cfg: cfg}
	env.open()
	return env
}

func (e *testEnv) open() *wiki.Service {
	e.t.Helper()
	pages, err := storage.NewPageStore(e.dir)
	if err != nil {
		e.t.Fatalf("NewPageStore: %v", err)
	}
	drafts, err := storage.NewDraftStore(e.dir)
	if err != nil {
		e.t.Fatalf("NewDraftStore: %v", err)
	}
	assetStore, err := assets.NewStore(e.dir, e.cfg.MaxAssetBytes)
	if err != nil {
		e.t.Fatalf("NewStore: %v", err)
	}
	svc, err := wiki.New(e.cfg, pages, drafts, assetStore)
	if err != nil {
		e.t.Fatalf("wiki.New: %v", err)
	}
	if err := svc.Load(); err != nil {
		e.t.Fatalf("svc.Load: %v", err)
	}
	e.pages = pages
	e.drafts = drafts
	e.assets = assetStore
	e.svc = svc
	return svc
}

func publishUserPage(t *testing.T, svc *wiki.Service, path, author, title string, tags []string, content string) *wiki.PublishResult {
	t.Helper()
	sess, err := svc.StartNewPage(path, author, title)
	if err != nil {
		t.Fatalf("StartNewPage(%q): %v", path, err)
	}
	draft, _, err := svc.SaveDraft(author, sess.PageID, sess.LockToken, sess.DraftVersion, title, tags, content)
	if err != nil {
		t.Fatalf("SaveDraft(%q): %v", path, err)
	}
	res, err := svc.Publish(author, sess.PageID, sess.LockToken, 0, draft.DraftVersion, draft.Title, draft.Tags, draft.Content)
	if err != nil {
		t.Fatalf("Publish(%q): %v", path, err)
	}
	return res
}

func mustParseAndValidate(t *testing.T, content string) (model.Document, string) {
	t.Helper()
	doc, err := markdown.Parse(content)
	if err != nil {
		t.Fatalf("markdown.Parse: %v", err)
	}
	if len(doc.Blocks) == 0 {
		t.Fatal("parsed document has no blocks")
	}
	doc = markdown.HydrateBlockIDs(doc, nil)
	if err := markdown.ValidateForPublish(doc); err != nil {
		t.Fatalf("ValidateForPublish: %v", err)
	}
	if err := markdown.ValidateBlockIDs(markdown.BlockIDs(doc)); err != nil {
		t.Fatalf("ValidateBlockIDs: %v", err)
	}
	canonical, err := markdown.Serialize(doc)
	if err != nil {
		t.Fatalf("markdown.Serialize: %v", err)
	}
	return doc, canonical
}

func TestEmbeddedPagesContentAndMarkdown(t *testing.T) {
	type pageExpect struct {
		title       string
		wikiTargets []string
		required    []string
		links       []string
	}
	expected := map[string]map[string]pageExpect{
		LangPL: {
			"warunki": {
				title:       "Warunki i zasady",
				wikiTargets: []string{"jak-korzystac"},
				required: []string{
					"publiczne", "passkey", "nie ma prywatnych stron", "właściciela",
					"autorstwo", "niezmienną rewizję", "draft", "opublikuj", "diff",
					"profilu", "imię i nazwisko", "#2", "30 dni",
					"nowy nick (stary nick)", "author_id", "passkeys", "kopie zapasowe",
					"wandal", "spam", "mit", "github.com/worotyns/mobiki",
				},
				links: []string{"/jak-korzystac"},
			},
			"jak-korzystac": {
				title:       "Jak korzystać z wiki",
				wikiTargets: []string{"warunki"},
				required: []string{
					"wspólna baza wiedzy", "szanuj", "wyszukiwa", "breadcrumbs",
					"linked from", "profil autora", "h1–h3", "pogrubienie", "kursywa",
					"cytaty", "bloki kodu", "linia pozioma", "obrazy", "wideo",
					"autosave", "blokada edycji", "publikacja", "historia rewizji",
					"diff", "restore", "passkey", "mcp", "pwa", "git", "restic",
					"[indeks](/index)", "[ostatnie zmiany](/recent)",
					"[losowa strona](/random)", "[on this day](/on-this-day)",
				},
				links: []string{"/warunki", "/index", "/recent", "/random", "/on-this-day"},
			},
		},
		LangEN: {
			"terms": {
				title:       "Terms and rules",
				wikiTargets: []string{"how-to-use"},
				required: []string{
					"public", "passkey", "private pages", `"owner"`, "authorship",
					"immutable revision", "draft", "publish", "diff", "profile",
					"first and last name", "#2", "30 days", "new nick (old nick)",
					"author_id", "passkeys", "backups", "vandalize", "spam", "mit",
					"github.com/worotyns/mobiki",
				},
				links: []string{"/how-to-use"},
			},
			"how-to-use": {
				title:       "How to use the wiki",
				wikiTargets: []string{"terms"},
				required: []string{
					"shared knowledge base", "respect", "search", "breadcrumbs",
					"linked from", "author profile", "h1–h3", "bold", "italic",
					"code block", "horizontal rule", "images", "video", "autosave",
					"edit lock", "deliberate publishing", "history and diff", "restore",
					"passkey", "mcp", "pwa", "git", "restic", "block ids",
					"[index](/index)", "[recent changes](/recent)",
					"[random page](/random)", "[on this day](/on-this-day)",
				},
				links: []string{"/terms", "/index", "/recent", "/random", "/on-this-day"},
			},
		},
		LangES: {
			"terminos": {
				title:       "Términos y normas",
				wikiTargets: []string{"como-usar"},
				required: []string{
					"públicas", "passkey", "páginas privadas", "«propietario»", "autoría",
					"revisión inmutable", "borrador", "publica", "diff", "perfil",
					"nombre completo", "#2", "30 días",
					"nuevo nombre (nombre anterior)", "author_id", "passkeys",
					"copias de seguridad", "vandalices", "spam", "mit",
					"github.com/worotyns/mobiki",
				},
				links: []string{"/como-usar"},
			},
			"como-usar": {
				title:       "Cómo usar la wiki",
				wikiTargets: []string{"terminos"},
				required: []string{
					"base de conocimiento compartida", "respeta", "buscar", "migas de pan",
					"enlazan", "perfil de autor", "h1–h3", "negrita", "cursiva",
					"bloques de código", "líneas horizontales", "imágenes", "vídeos",
					"guardado automático", "bloqueo de edición", "publicación deliberada",
					"historial y diff", "restaurar", "passkeys", "mcp", "pwa", "git",
					"restic", "markdown", "1.0.0",
					"[índice](/index)", "[cambios recientes](/recent)",
					"[página aleatoria](/random)", "[un día como hoy](/on-this-day)",
				},
				links: []string{"/terminos", "/index", "/recent", "/random", "/on-this-day"},
			},
		},
	}

	for lang, wantPages := range expected {
		pages, err := Pages(lang)
		if err != nil {
			t.Fatalf("Pages(%q): %v", lang, err)
		}
		if len(pages) != len(wantPages) {
			t.Fatalf("Pages(%q) returned %d pages, want %d", lang, len(pages), len(wantPages))
		}
		for _, page := range pages {
			want, ok := wantPages[page.Path]
			if !ok {
				t.Fatalf("Pages(%q) returned unexpected path %q", lang, page.Path)
			}
			if page.Title != want.title {
				t.Errorf("%s/%s title = %q, want %q", lang, page.Path, page.Title, want.title)
			}
			if len(page.Tags) != 1 || page.Tags[0] != "meta" {
				t.Errorf("%s/%s tags = %v, want [meta]", lang, page.Path, page.Tags)
			}
			if _, err := fsutil.NormalizePagePath(page.Path); err != nil {
				t.Errorf("%s/%s invalid path: %v", lang, page.Path, err)
			}
			lower := strings.ToLower(page.Content)
			if strings.Contains(lower, "<!-- block:") {
				t.Errorf("%s/%s contains block markers", lang, page.Path)
			}
			if strings.Contains(lower, "<script") || strings.Contains(lower, "javascript:") {
				t.Errorf("%s/%s contains unsafe raw HTML/JS", lang, page.Path)
			}
			for _, needle := range want.required {
				if !strings.Contains(lower, strings.ToLower(needle)) {
					t.Errorf("%s/%s missing required text %q", lang, page.Path, needle)
				}
			}

			doc, canonical := mustParseAndValidate(t, page.Content)
			if strings.Contains(canonical, "<!-- block:") {
				t.Errorf("%s/%s canonical markdown contains block markers", lang, page.Path)
			}
			// Canonical serialization is stable on a second pass.
			doc2, err := markdown.Parse(canonical)
			if err != nil {
				t.Fatalf("%s/%s reparse canonical: %v", lang, page.Path, err)
			}
			doc2 = markdown.HydrateBlockIDs(doc2, nil)
			if err := markdown.ValidateForPublish(doc2); err != nil {
				t.Fatalf("%s/%s validate canonical: %v", lang, page.Path, err)
			}
			canonical2, err := markdown.Serialize(doc2)
			if err != nil {
				t.Fatalf("%s/%s serialize canonical: %v", lang, page.Path, err)
			}
			if canonical != canonical2 {
				t.Errorf("%s/%s canonical serialization is not stable", lang, page.Path)
			}

			blockTypes := make(map[string]bool)
			wikiTargets := make(map[string]bool)
			hasBold := false
			hasItalic := false
			var scan func([]model.Inline)
			scan = func(inlines []model.Inline) {
				for _, in := range inlines {
					if in.Kind == model.InlineWikiLink {
						wikiTargets[in.Target] = true
					}
					if in.Bold {
						hasBold = true
					}
					if in.Italic {
						hasItalic = true
					}
				}
			}
			for _, block := range doc.Blocks {
				blockTypes[block.Type] = true
				scan(block.Inlines)
				for _, item := range block.Items {
					scan(item)
				}
			}
			for _, target := range want.wikiTargets {
				if !wikiTargets[target] {
					t.Errorf("%s/%s missing parsed wiki link [[%s]]", lang, page.Path, target)
				}
			}
			if !hasBold {
				t.Errorf("%s/%s has no bold inline", lang, page.Path)
			}
			if !hasItalic {
				t.Errorf("%s/%s has no italic inline", lang, page.Path)
			}
			requiredBlocks := []string{
				model.BlockHeading, model.BlockParagraph, model.BlockBulletList,
			}
			if strings.Contains(page.Path, "jak-korzystac") || strings.Contains(page.Path, "how-to-use") || strings.Contains(page.Path, "como-usar") {
				requiredBlocks = append(requiredBlocks,
					model.BlockCodeBlock, model.BlockHorizontalRule)
			} else {
				requiredBlocks = append(requiredBlocks, model.BlockOrderedList)
			}
			for _, blockType := range requiredBlocks {
				if !blockTypes[blockType] {
					t.Errorf("%s/%s missing parsed block type %q", lang, page.Path, blockType)
				}
			}

			rendered, err := markdown.Render(doc)
			if err != nil {
				t.Fatalf("%s/%s markdown.Render: %v", lang, page.Path, err)
			}
			html := strings.ToLower(string(rendered))
			if strings.Contains(html, "<script") || strings.Contains(html, "javascript:") {
				t.Errorf("%s/%s rendered unsafe HTML", lang, page.Path)
			}
			for _, link := range want.links {
				if !strings.Contains(string(rendered), `href="`+link+`"`) {
					t.Errorf("%s/%s rendered HTML missing link %q", lang, page.Path, link)
				}
			}
		}
	}
}

func TestPagesAndExpandLanguagesValidation(t *testing.T) {
	if _, err := Pages("de"); err == nil {
		t.Fatal("Pages(de) returned nil error")
	}
	if _, err := Pages("all"); err == nil {
		t.Fatal("Pages(all) returned nil error")
	}
	if _, err := Pages(""); err == nil {
		t.Fatal("Pages(empty) returned nil error")
	}
	if _, err := ExpandLanguages("de"); err == nil {
		t.Fatal("ExpandLanguages(de) returned nil error")
	}
	if DefaultLanguage() != LangEN {
		t.Fatalf("DefaultLanguage() = %q, want %q", DefaultLanguage(), LangEN)
	}
	if got := SupportedLanguages(); len(got) != 3 || got[0] != LangEN || got[1] != LangPL || got[2] != LangES {
		t.Fatalf("SupportedLanguages() = %v", got)
	}
	got, err := ExpandLanguages("all")
	if err != nil || len(got) != 3 || got[0] != LangEN || got[1] != LangPL || got[2] != LangES {
		t.Fatalf("ExpandLanguages(all) = %v, %v", got, err)
	}
	got, err = ExpandLanguages("EN")
	if err != nil || len(got) != 1 || got[0] != LangEN {
		t.Fatalf("ExpandLanguages(EN) = %v, %v", got, err)
	}
	got, err = ExpandLanguages("es")
	if err != nil || len(got) != 1 || got[0] != LangES {
		t.Fatalf("ExpandLanguages(es) = %v, %v", got, err)
	}
	if got, err = ExpandLanguages(""); err == nil || got != nil {
		t.Fatalf("ExpandLanguages(empty) = %v, %v; want error", got, err)
	}

	seen := make(map[string]string)
	for _, lang := range SupportedLanguages() {
		pages, err := Pages(lang)
		if err != nil {
			t.Fatalf("Pages(%q): %v", lang, err)
		}
		if len(pages) != 2 {
			t.Errorf("Pages(%q) count = %d, want 2", lang, len(pages))
		}
		for _, page := range pages {
			if prior, ok := seen[page.Path]; ok {
				t.Errorf("path %q collides between %s and %s", page.Path, prior, lang)
			}
			seen[page.Path] = lang
		}
	}
}

func TestApplyPolishCreatesPagesAuthorAndIndexes(t *testing.T) {
	env := newTestEnv(t)
	fixedNow := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

	report, err := Apply(context.Background(), env.svc, Options{
		DataDir: env.dir,
		Lang:    LangPL,
		Now:     func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if report.AuthorID != SystemAuthorID || report.AuthorStatus != AuthorStatusCreated {
		t.Fatalf("author report = %q, %q", report.AuthorID, report.AuthorStatus)
	}
	if len(report.Results) != 2 || report.Created() != 2 || report.Skipped() != 0 {
		t.Fatalf("results = %+v", report.Results)
	}
	for _, res := range report.Results {
		if res.Status != StatusCreated || res.Revision != 1 || res.PageID == "" {
			t.Fatalf("result = %+v", res)
		}
		if _, ok := env.svc.LockStatus(res.PageID); ok {
			t.Errorf("lock still active for %s", res.Path)
		}
	}

	// System author exists as a valid auth record without credentials.
	authorPath := filepath.Join(env.dir, "authors", SystemAuthorID+".json")
	rawAuthor, err := os.ReadFile(authorPath)
	if err != nil {
		t.Fatalf("read system author: %v", err)
	}
	var stored auth.Author
	if err := json.Unmarshal(rawAuthor, &stored); err != nil {
		t.Fatalf("decode system author: %v", err)
	}
	if stored.SchemaVersion != auth.AuthorSchemaVersion || stored.AuthorID != SystemAuthorID ||
		stored.DisplayName != SystemAuthorName || len(stored.Credentials) != 0 ||
		!stored.CreatedAt.Equal(fixedNow) {
		t.Fatalf("stored author = %+v", stored)
	}
	authSvc, err := auth.NewService(auth.Config{
		DataDir:    env.dir,
		SiteName:   env.cfg.SiteName,
		BaseURL:    env.cfg.BaseURL,
		SessionTTL: env.cfg.SessionTTLDuration,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	author, err := authSvc.GetAuthor(SystemAuthorID)
	if err != nil {
		t.Fatalf("GetAuthor(%s): %v", SystemAuthorID, err)
	}
	if author.DisplayName != SystemAuthorName || len(author.Credentials) != 0 {
		t.Fatalf("author = %+v", author)
	}

	wantTitles := map[string]string{
		"warunki":       "Warunki i zasady",
		"jak-korzystac": "Jak korzystać z wiki",
	}
	for path, title := range wantTitles {
		view, err := env.svc.GetPage(path)
		if err != nil {
			t.Fatalf("GetPage(%q): %v", path, err)
		}
		meta := view.Snapshot.Meta
		if meta.Title != title || meta.Path != path || view.Snapshot.Revision != 1 ||
			meta.CreatedBy != SystemAuthorID || meta.UpdatedBy != SystemAuthorID ||
			meta.PublishedRevision != 1 {
			t.Errorf("%s meta = %+v", path, meta)
		}
		if strings.Contains(view.Snapshot.Content, "<!-- block:") {
			t.Errorf("%s content contains block markers", path)
		}
		if len(meta.Blocks) == 0 {
			t.Errorf("%s has no block metadata", path)
		}
		for _, block := range meta.Blocks {
			if block.CreatedBy != SystemAuthorID || block.UpdatedBy != SystemAuthorID {
				t.Errorf("%s block %s author = %s/%s", path, block.ID, block.CreatedBy, block.UpdatedBy)
			}
			if err := fsutil.ValidateBlockID(block.ID); err != nil {
				t.Errorf("%s block id %q: %v", path, block.ID, err)
			}
		}
		hist, err := env.svc.History(path)
		if err != nil || len(hist) != 1 || hist[0].Revision != 1 || hist[0].Meta.CreatedBy != SystemAuthorID {
			t.Errorf("%s history = %+v, %v", path, hist, err)
		}
		rec, ok := env.svc.GetByPath(path)
		if !ok || rec.Title != title || rec.Revision != 1 || rec.CreatedBy != SystemAuthorID {
			t.Errorf("%s GetByPath = %+v, %v", path, rec, ok)
		}
		exists, err := env.svc.PageExists(path)
		if err != nil || !exists {
			t.Errorf("%s PageExists = %v, %v", path, exists, err)
		}
		rendered := strings.ToLower(string(view.HTML))
		if strings.Contains(rendered, "<script") || strings.Contains(rendered, "javascript:") {
			t.Errorf("%s rendered unsafe HTML", path)
		}
	}

	if bl := env.svc.Backlinks("jak-korzystac"); len(bl) != 1 || bl[0].Path != "warunki" {
		t.Errorf("backlinks(jak-korzystac) = %+v", bl)
	}
	if bl := env.svc.Backlinks("warunki"); len(bl) != 1 || bl[0].Path != "jak-korzystac" {
		t.Errorf("backlinks(warunki) = %+v", bl)
	}
	if hits := env.svc.Search("MIT", 10); len(hits) != 1 || hits[0].Path != "warunki" {
		t.Errorf("search(MIT) = %+v", hits)
	}
	if hits := env.svc.Search("backlinki", 10); len(hits) == 0 || hits[0].Path != "jak-korzystac" {
		t.Errorf("search(backlinki) = %+v", hits)
	}
	if recent := env.svc.Recent(10); len(recent) != 2 {
		t.Errorf("recent = %+v", recent)
	}
	if all := env.svc.AllPages(); len(all) != 2 {
		t.Errorf("all pages = %+v", all)
	}
	stats := env.svc.AuthorStats(SystemAuthorID)
	if stats.CreatedBlocks == 0 || stats.CurrentBlocks == 0 {
		t.Errorf("author stats = %+v", stats)
	}

	// No drafts remain after publishing.
	assertNoDrafts(t, env.dir)

	// A fresh service restart sees the seeded pages.
	restarted := env.open()
	if view, err := restarted.GetPage("warunki"); err != nil || view.Record.Revision != 1 {
		t.Fatalf("restarted GetPage = %+v, %v", view, err)
	}
}

func assertNoDrafts(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, "drafts"))
	if err != nil {
		t.Fatalf("read drafts dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			t.Errorf("unexpected leftover draft %q", entry.Name())
		}
	}
}

func snapshotFiles(t *testing.T, dataDir string, paths ...string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(paths))
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(dataDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		out[rel] = data
	}
	return out
}

func TestApplyIdempotentSecondRun(t *testing.T) {
	env := newTestEnv(t)
	firstNow := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	report, err := Apply(context.Background(), env.svc, Options{
		DataDir: env.dir,
		Lang:    LangPL,
		Now:     func() time.Time { return firstNow },
	})
	if err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if report.Created() != 2 {
		t.Fatalf("first run results = %+v", report.Results)
	}

	tracked := []string{
		"authors/" + SystemAuthorID + ".json",
		"pages/warunki/current.json",
		"pages/warunki/revisions/000001/page.md",
		"pages/warunki/revisions/000001/page.json",
		"pages/jak-korzystac/current.json",
		"pages/jak-korzystac/revisions/000001/page.md",
		"pages/jak-korzystac/revisions/000001/page.json",
	}
	before := snapshotFiles(t, env.dir, tracked...)

	secondNow := firstNow.Add(24 * time.Hour)
	report2, err := Apply(context.Background(), env.svc, Options{
		DataDir: env.dir,
		Lang:    LangPL,
		Now:     func() time.Time { return secondNow },
	})
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if report2.AuthorStatus != AuthorStatusExists || report2.Created() != 0 || report2.Skipped() != 2 {
		t.Fatalf("second report = %+v", report2)
	}
	for _, res := range report2.Results {
		if res.Status != StatusSkipped || res.Reason != SkipReasonExists {
			t.Errorf("second result = %+v", res)
		}
	}

	after := snapshotFiles(t, env.dir, tracked...)
	for _, rel := range tracked {
		if string(before[rel]) != string(after[rel]) {
			t.Errorf("%s changed on second run", rel)
		}
	}
	for path := range map[string]string{"warunki": "", "jak-korzystac": ""} {
		view, err := env.svc.GetPage(path)
		if err != nil || view.Snapshot.Revision != 1 {
			t.Errorf("%s after second run = %+v, %v", path, view, err)
		}
		revs, err := os.ReadDir(filepath.Join(env.dir, "pages", path, "revisions"))
		if err != nil || len(revs) != 1 {
			t.Errorf("%s revisions = %v, %v", path, revs, err)
		}
	}
	assertNoDrafts(t, env.dir)
}

func TestApplyDoesNotOverwriteExistingUserPage(t *testing.T) {
	env := newTestEnv(t)
	const userAuthor = "author-user01"
	userContent := "## User page\n\nOriginal **user** content.\n"
	res := publishUserPage(t, env.svc, "warunki", userAuthor, "User Conditions", []string{"user"}, userContent)
	if res.Revision != 1 {
		t.Fatalf("user publish revision = %d", res.Revision)
	}
	tracked := []string{
		"pages/warunki/current.json",
		"pages/warunki/revisions/000001/page.md",
		"pages/warunki/revisions/000001/page.json",
	}
	before := snapshotFiles(t, env.dir, tracked...)

	report, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangPL})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if report.Created() != 1 || report.Skipped() != 1 {
		t.Fatalf("report = %+v", report.Results)
	}
	var warunki Result
	for _, r := range report.Results {
		if r.Path == "warunki" {
			warunki = r
		}
	}
	if warunki.Status != StatusSkipped || warunki.Reason != SkipReasonExists || warunki.Revision != 0 {
		t.Fatalf("warunki result = %+v", warunki)
	}

	view, err := env.svc.GetPage("warunki")
	if err != nil {
		t.Fatalf("GetPage(warunki): %v", err)
	}
	if view.Snapshot.Revision != 1 || view.Snapshot.Meta.Title != "User Conditions" ||
		view.Snapshot.Meta.CreatedBy != userAuthor || view.Snapshot.Meta.UpdatedBy != userAuthor ||
		!strings.Contains(view.Snapshot.Content, "Original **user** content.") {
		t.Fatalf("user page changed: %+v", view.Snapshot)
	}
	if hist, err := env.svc.History("warunki"); err != nil || len(hist) != 1 {
		t.Fatalf("user page history = %+v, %v", hist, err)
	}
	after := snapshotFiles(t, env.dir, tracked...)
	for _, rel := range tracked {
		if string(before[rel]) != string(after[rel]) {
			t.Errorf("%s changed for existing user page", rel)
		}
	}
	if _, err := env.svc.GetPage("jak-korzystac"); err != nil {
		t.Errorf("missing seeded page jak-korzystac: %v", err)
	}
}

func TestApplySkipsPathWithExistingUserDraft(t *testing.T) {
	env := newTestEnv(t)
	const userAuthor = "author-user02"
	sess, err := env.svc.StartNewPage("warunki", userAuthor, "User Draft")
	if err != nil {
		t.Fatalf("StartNewPage: %v", err)
	}
	draftContent := "Draft **content** by user.\n"
	draft, _, err := env.svc.SaveDraft(userAuthor, sess.PageID, sess.LockToken, sess.DraftVersion, "User Draft", nil, draftContent)
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	draftPath := filepath.Join(env.dir, "drafts", sess.PageID+".json")
	before, err := os.ReadFile(draftPath)
	if err != nil {
		t.Fatalf("read draft: %v", err)
	}

	report, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangPL})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if report.Created() != 1 || report.Skipped() != 1 {
		t.Fatalf("report = %+v", report.Results)
	}
	var warunki Result
	for _, r := range report.Results {
		if r.Path == "warunki" {
			warunki = r
		}
	}
	if warunki.Status != StatusSkipped || warunki.Reason != SkipReasonDraft {
		t.Fatalf("warunki result = %+v", warunki)
	}
	exists, err := env.svc.PageExists("warunki")
	if err != nil || exists {
		t.Fatalf("PageExists(warunki) = %v, %v", exists, err)
	}
	after, err := os.ReadFile(draftPath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("user draft changed: %v", err)
	}
	stored, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil || stored.Content != draft.Content || stored.DraftVersion != draft.DraftVersion {
		t.Fatalf("stored draft = %+v, %v", stored, err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); !ok {
		t.Fatal("user edit lock was released")
	}
}

func TestApplyEnglishCreatesTermsAndHowToUse(t *testing.T) {
	env := newTestEnv(t)
	report, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangEN})
	if err != nil {
		t.Fatalf("Apply(en): %v", err)
	}
	if report.Created() != 2 || report.AuthorStatus != AuthorStatusCreated {
		t.Fatalf("report = %+v", report)
	}
	want := map[string]string{
		"terms":      "Terms and rules",
		"how-to-use": "How to use the wiki",
	}
	all := env.svc.AllPages()
	if len(all) != 2 {
		t.Fatalf("AllPages = %+v", all)
	}
	for path, title := range want {
		view, err := env.svc.GetPage(path)
		if err != nil {
			t.Fatalf("GetPage(%q): %v", path, err)
		}
		if view.Snapshot.Meta.Title != title || view.Snapshot.Revision != 1 ||
			view.Snapshot.Meta.CreatedBy != SystemAuthorID || view.Snapshot.Meta.UpdatedBy != SystemAuthorID {
			t.Errorf("%s meta = %+v", path, view.Snapshot.Meta)
		}
	}
	if exists, _ := env.svc.PageExists("warunki"); exists {
		t.Error("Polish page was created by English seed")
	}
	if bl := env.svc.Backlinks("how-to-use"); len(bl) != 1 || bl[0].Path != "terms" {
		t.Errorf("backlinks(how-to-use) = %+v", bl)
	}
	if bl := env.svc.Backlinks("terms"); len(bl) != 1 || bl[0].Path != "how-to-use" {
		t.Errorf("backlinks(terms) = %+v", bl)
	}
	assertNoDrafts(t, env.dir)
}

func TestApplySpanishCreatesPagesIdempotently(t *testing.T) {
	env := newTestEnv(t)
	report, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangES})
	if err != nil {
		t.Fatalf("Apply(es): %v", err)
	}
	want := map[string]string{
		"terminos":  "Términos y normas",
		"como-usar": "Cómo usar la wiki",
	}
	if report.Created() != len(want) || report.Skipped() != 0 {
		t.Fatalf("first report = %+v", report)
	}
	for path, title := range want {
		view, err := env.svc.GetPage(path)
		if err != nil {
			t.Fatalf("GetPage(%q): %v", path, err)
		}
		if view.Snapshot.Meta.Title != title || view.Snapshot.Revision != 1 ||
			view.Snapshot.Meta.CreatedBy != SystemAuthorID || len(view.Snapshot.Meta.Tags) != 1 ||
			view.Snapshot.Meta.Tags[0] != "meta" {
			t.Errorf("%s meta = %+v", path, view.Snapshot.Meta)
		}
	}
	if exists, _ := env.svc.PageExists("terms"); exists {
		t.Error("English page was created by Spanish seed")
	}
	if exists, _ := env.svc.PageExists("warunki"); exists {
		t.Error("Polish page was created by Spanish seed")
	}
	if bl := env.svc.Backlinks("como-usar"); len(bl) != 1 || bl[0].Path != "terminos" {
		t.Errorf("backlinks(como-usar) = %+v", bl)
	}
	if bl := env.svc.Backlinks("terminos"); len(bl) != 1 || bl[0].Path != "como-usar" {
		t.Errorf("backlinks(terminos) = %+v", bl)
	}

	before := snapshotFiles(t, env.dir,
		"pages/terminos/current.json",
		"pages/terminos/revisions/000001/page.md",
		"pages/como-usar/current.json",
		"pages/como-usar/revisions/000001/page.md",
	)
	report, err = Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangES})
	if err != nil {
		t.Fatalf("second Apply(es): %v", err)
	}
	if report.Created() != 0 || report.Skipped() != 2 {
		t.Fatalf("second report = %+v", report)
	}
	after := snapshotFiles(t, env.dir,
		"pages/terminos/current.json",
		"pages/terminos/revisions/000001/page.md",
		"pages/como-usar/current.json",
		"pages/como-usar/revisions/000001/page.md",
	)
	for path := range before {
		if string(before[path]) != string(after[path]) {
			t.Errorf("%s changed on second Spanish run", path)
		}
	}
}

func TestApplyInvalidLanguageAndCanceledContext(t *testing.T) {
	env := newTestEnv(t)
	if _, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: "de"}); err == nil {
		t.Fatal("Apply(de) returned nil error")
	}
	if _, err := os.Stat(filepath.Join(env.dir, "authors", SystemAuthorID+".json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("author file created for invalid language: %v", err)
	}
	if all := env.svc.AllPages(); len(all) != 0 {
		t.Fatalf("pages created for invalid language: %+v", all)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Apply(ctx, env.svc, Options{DataDir: env.dir, Lang: LangPL}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Apply error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "authors", SystemAuthorID+".json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("author file created for canceled context: %v", err)
	}
}

func TestApplyDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	report, err := Apply(context.Background(), nil, Options{
		DataDir: dataDir,
		Lang:    LangPL,
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("dry-run Apply: %v", err)
	}
	if report.AuthorStatus != AuthorStatusWouldCreate || report.WouldCreate() != 2 || report.Created() != 0 {
		t.Fatalf("dry-run report = %+v", report)
	}
	for _, res := range report.Results {
		if res.Status != StatusWouldCreate {
			t.Errorf("dry-run result = %+v", res)
		}
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dry-run created data dir: %v", err)
	}

	env := newTestEnv(t)
	if _, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangPL}); err != nil {
		t.Fatalf("real Apply: %v", err)
	}
	report2, err := Apply(context.Background(), nil, Options{
		DataDir: env.dir,
		Lang:    LangPL,
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("dry-run after seed: %v", err)
	}
	if report2.AuthorStatus != AuthorStatusExists || report2.WouldCreate() != 0 || report2.Skipped() != 2 {
		t.Fatalf("dry-run after seed report = %+v", report2)
	}
}

func TestApplyDoesNotOverwriteExistingSystemAuthor(t *testing.T) {
	env := newTestEnv(t)
	customNow := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	custom := auth.Author{
		SchemaVersion: auth.AuthorSchemaVersion,
		AuthorID:      SystemAuthorID,
		DisplayName:   "Custom Team",
		CreatedAt:     customNow,
	}
	path := filepath.Join(env.dir, "authors", SystemAuthorID+".json")
	if err := fsutil.WriteJSONAtomic(path, custom, 0o600); err != nil {
		t.Fatalf("write custom author: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), env.svc, Options{DataDir: env.dir, Lang: LangPL})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if report.AuthorStatus != AuthorStatusExists || report.Created() != 2 {
		t.Fatalf("report = %+v", report)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("existing system author file was overwritten")
	}
	if got, err := env.svc.GetPage("warunki"); err != nil || got.Snapshot.Meta.CreatedBy != SystemAuthorID {
		t.Fatalf("seeded page = %+v, %v", got, err)
	}
}
