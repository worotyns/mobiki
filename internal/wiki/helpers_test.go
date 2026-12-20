package wiki

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

const (
	authorA = "author-aaaaaa"
	authorB = "author-bbbbbb"
	authorC = "author-cccccc"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

type testEnv struct {
	t      *testing.T
	dir    string
	cfg    config.Config
	pages  *storage.PageStore
	drafts *storage.DraftStore
	assets *assets.Store
	clock  *fakeClock
	svc    *Service
}

func newTestEnv(t *testing.T, opts ...Option) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	if err := config.InitDataDir(dir); err != nil {
		t.Fatalf("InitDataDir: %v", err)
	}
	env := &testEnv{
		t:     t,
		dir:   dir,
		cfg:   cfg,
		clock: &fakeClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
	}
	env.openStores()
	allOpts := append([]Option{WithClock(env.clock.Now), WithRand(rand.New(rand.NewSource(42)))}, opts...)
	svc, err := New(env.cfg, env.pages, env.drafts, env.assets, allOpts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	env.svc = svc
	return env
}

func (e *testEnv) openStores() {
	e.t.Helper()
	pages, err := storage.NewPageStore(e.dir)
	if err != nil {
		e.t.Fatalf("NewPageStore: %v", err)
	}
	drafts, err := storage.NewDraftStore(e.dir)
	if err != nil {
		e.t.Fatalf("NewDraftStore: %v", err)
	}
	assetsStore, err := assets.NewStore(e.dir, e.cfg.MaxAssetBytes)
	if err != nil {
		e.t.Fatalf("NewStore: %v", err)
	}
	e.pages = pages
	e.drafts = drafts
	e.assets = assetsStore
}

// reopen simulates a process restart: fresh stores and service over the same
// data directory, with all in-memory locks invalidated.
func (e *testEnv) reopen(opts ...Option) *Service {
	e.t.Helper()
	e.openStores()
	allOpts := append([]Option{WithClock(e.clock.Now), WithRand(rand.New(rand.NewSource(42)))}, opts...)
	svc, err := New(e.cfg, e.pages, e.drafts, e.assets, allOpts...)
	if err != nil {
		e.t.Fatalf("New after reopen: %v", err)
	}
	e.svc = svc
	return svc
}

func para(id, text string) string {
	return "<!-- block:" + id + " -->\n" + text
}

func buildDoc(blocks ...string) string {
	if len(blocks) == 0 {
		return ""
	}
	return strings.Join(blocks, "\n\n") + "\n"
}

// cleanContent returns the canonical clean-Markdown serialization of raw.
func cleanContent(raw string) string {
	doc, err := markdown.Parse(raw)
	if err != nil {
		panic(err)
	}
	out, err := markdown.Serialize(doc)
	if err != nil {
		panic(err)
	}
	return out
}

func publishNew(t *testing.T, svc *Service, path, author, title string, tags []string, content string) *PublishResult {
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

func openEditor(t *testing.T, svc *Service, path, author string) *EditorSession {
	t.Helper()
	sess, err := svc.OpenEditor(path, author)
	if err != nil {
		t.Fatalf("OpenEditor(%q, %q): %v", path, author, err)
	}
	return sess
}

func saveDraft(t *testing.T, svc *Service, sess *EditorSession, author, title string, tags []string, content string) *model.Draft {
	t.Helper()
	draft, expires, err := svc.SaveDraft(author, sess.PageID, sess.LockToken, sess.DraftVersion, title, tags, content)
	if err != nil {
		t.Fatalf("SaveDraft(%q): %v", sess.Path, err)
	}
	sess.Title = draft.Title
	sess.Tags = append([]string(nil), draft.Tags...)
	sess.Content = draft.Content
	sess.DraftVersion = draft.DraftVersion
	sess.LockExpiresAt = expires
	return draft
}

func publishDraft(t *testing.T, svc *Service, sess *EditorSession, author string, expectedRevision int) *PublishResult {
	t.Helper()
	res, err := svc.Publish(author, sess.PageID, sess.LockToken, expectedRevision, sess.DraftVersion, sess.Title, sess.Tags, sess.Content)
	if err != nil {
		t.Fatalf("Publish(%q): %v", sess.Path, err)
	}
	return res
}

func readCacheFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "indexes", name))
	if err != nil {
		t.Fatalf("read index cache %s: %v", name, err)
	}
	return data
}

func readMetaFile(t *testing.T, path string) model.PageMeta {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var meta model.PageMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return meta
}
