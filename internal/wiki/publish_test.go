package wiki

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

func TestPublishNewPageMetadataIndexAndCleanup(t *testing.T) {
	env := newTestEnv(t)
	if err := env.svc.Load(); err != nil {
		t.Fatal(err)
	}
	t0 := env.clock.Now()
	ttl := env.cfg.PageLockTTLDuration

	sess, err := env.svc.StartNewPage("articles/hello", authorA, "Hello World")
	if err != nil {
		t.Fatal(err)
	}
	content := buildDoc(
		para("block-a1", "Hello **wiki** linking [[target]]"),
		para("block-a2", "![image](/assets/asset-abcdef123456)"),
	)
	draft := saveDraft(t, env.svc, sess, authorA, "Hello World", []string{"  tag1 ", "tag1", "tag2"}, content)
	if draft.DraftVersion != 2 || !sess.LockExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("draft after save = %+v, expiry=%v", draft, sess.LockExpiresAt)
	}
	res, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 0, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content)
	if err != nil {
		t.Fatalf("Publish new page: %v", err)
	}
	if res.PageID != sess.PageID || res.Path != "articles/hello" || res.Revision != 1 || res.URL != "/articles/hello" {
		t.Fatalf("PublishResult = %+v", res)
	}

	// Draft is removed and lock released after successful publishing.
	if _, err := env.drafts.LoadDraft(sess.PageID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("draft after publish error = %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("lock still active after publish")
	}
	if _, err := env.svc.Heartbeat(sess.PageID, sess.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("heartbeat after publish error = %v", err)
	}

	// Files exist in pages/<path>/revisions/000001.
	revDir := filepath.Join(env.dir, "pages", "articles", "hello", "revisions", "000001")
	mdBytes, err := os.ReadFile(filepath.Join(revDir, "page.md"))
	if err != nil {
		t.Fatalf("read page.md: %v", err)
	}
	if string(mdBytes) != draft.Content {
		t.Fatalf("page.md = %q, want %q", mdBytes, draft.Content)
	}
	meta := readMetaFile(t, filepath.Join(revDir, "page.json"))
	wantBlocks := []model.BlockMeta{
		{ID: "block-a1", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t0, UpdatedBy: authorA, UpdatedAt: t0},
		{ID: "block-a2", Type: model.BlockImage, CreatedBy: authorA, CreatedAt: t0, UpdatedBy: authorA, UpdatedAt: t0},
	}
	if meta.SchemaVersion != model.SchemaVersion || meta.PageID != sess.PageID || meta.Path != "articles/hello" ||
		meta.Title != "Hello World" || !meta.CreatedAt.Equal(t0) || !meta.UpdatedAt.Equal(t0) ||
		meta.CreatedBy != authorA || meta.UpdatedBy != authorA || meta.PublishedRevision != 1 ||
		!reflect.DeepEqual(meta.Tags, []string{"tag1", "tag2"}) ||
		!reflect.DeepEqual(meta.Assets, []string{"asset-abcdef123456"}) ||
		!reflect.DeepEqual(meta.Blocks, wantBlocks) {
		t.Fatalf("page meta = %+v", meta)
	}

	view, err := env.svc.GetPage("articles/hello")
	if err != nil {
		t.Fatalf("GetPage: %v", err)
	}
	if !contains(string(view.HTML), "<strong>wiki</strong>") || !contains(string(view.HTML), `href="/target"`) {
		t.Fatalf("rendered HTML = %s", view.HTML)
	}
	if view.Record.Title != "Hello World" || view.Record.Revision != 1 || view.Record.PageID != sess.PageID {
		t.Fatalf("record = %+v", view.Record)
	}
	if bl := env.svc.Backlinks("target"); len(bl) != 1 || bl[0].Path != "articles/hello" {
		t.Fatalf("backlinks = %+v", bl)
	}
	if hits := env.svc.Search("hello", 10); len(hits) != 1 || hits[0].Path != "articles/hello" {
		t.Fatalf("search = %+v", hits)
	}
	if hits := env.svc.Search("tag2", 10); len(hits) != 1 || hits[0].Path != "articles/hello" {
		t.Fatalf("tag search = %+v", hits)
	}
	stats := env.svc.AuthorStats(authorA)
	if stats.CreatedBlocks != 2 || stats.PublishedChanges != 2 || stats.UniqueEditedBlocks != 2 || stats.CurrentBlocks != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	if data := readCacheFile(t, env.dir, "pages.json"); !contains(string(data), `"path": "articles/hello"`) {
		t.Fatalf("pages.json missing published page: %s", data)
	}

	// A restart reloads identical state from disk.
	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatalf("Load after restart: %v", err)
	}
	restarted, err := svc.GetPage("articles/hello")
	if err != nil {
		t.Fatalf("GetPage after restart: %v", err)
	}
	if restarted.Record.Title != "Hello World" || restarted.Record.Revision != 1 ||
		!reflect.DeepEqual(restarted.Record.Tags, []string{"tag1", "tag2"}) ||
		!reflect.DeepEqual(restarted.Record.Blocks, wantBlocks) {
		t.Fatalf("restarted record = %+v", restarted.Record)
	}
	if st := svc.AuthorStats(authorA); st != stats {
		t.Fatalf("restarted stats = %+v, want %+v", st, stats)
	}
}

func TestPublishEmptyPageAllowed(t *testing.T) {
	env := newTestEnv(t)
	sess, err := env.svc.StartNewPage("empty/page", authorA, "Empty Page")
	if err != nil {
		t.Fatal(err)
	}
	res, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 0, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content)
	if err != nil {
		t.Fatalf("Publish empty new page: %v", err)
	}
	if res.Revision != 1 {
		t.Fatalf("revision = %d", res.Revision)
	}
	view, err := env.svc.GetPage("empty/page")
	if err != nil {
		t.Fatalf("GetPage: %v", err)
	}
	if len(view.Snapshot.Meta.Blocks) != 0 || len(view.Snapshot.Meta.Assets) != 0 || view.Snapshot.Content != "" {
		t.Fatalf("empty page snapshot = %+v", view.Snapshot)
	}
	if string(view.HTML) != "" {
		t.Fatalf("empty page HTML = %q", view.HTML)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "pages", "empty", "page", "revisions", "000001", "page.md")); err != nil {
		t.Fatalf("empty page.md missing: %v", err)
	}
}

func TestPublishEditBlockMetadataSearchBacklinksStats(t *testing.T) {
	env := newTestEnv(t)
	t1 := env.clock.Now()
	res1 := publishNew(t, env.svc, "page/article", authorA, "Title One", []string{"oldtag"}, buildDoc(
		para("block-a", "Alpha same [[target-one]]"),
		para("block-b", "Beta original"),
		para("block-d", "Delta to remove"),
	))
	if res1.Revision != 1 {
		t.Fatalf("rev1 = %+v", res1)
	}

	env.clock.Advance(time.Hour)
	t2 := env.clock.Now()
	sess := openEditor(t, env.svc, "page/article", authorB)
	if sess.BaseRevision != 1 || sess.Title != "Title One" {
		t.Fatalf("editor session = %+v", sess)
	}
	content2 := buildDoc(
		para("block-a", "Alpha same [[target-one]]"),
		para("block-b", "Beta changed [[target-two]]"),
		para("block-c", "Gamma new"),
	)
	draft := saveDraft(t, env.svc, sess, authorB, "Title Two", []string{"newtag", "second"}, content2)
	res2, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content)
	if err != nil {
		t.Fatalf("Publish edit: %v", err)
	}
	if res2.Revision != 2 || res2.PageID != res1.PageID || res2.Path != "page/article" {
		t.Fatalf("rev2 result = %+v", res2)
	}

	current, err := env.pages.LoadCurrent("page/article")
	if err != nil {
		t.Fatal(err)
	}
	meta := current.Meta
	if !meta.CreatedAt.Equal(t1) || meta.CreatedBy != authorA || !meta.UpdatedAt.Equal(t2) || meta.UpdatedBy != authorB ||
		meta.Title != "Title Two" || meta.PublishedRevision != 2 || !reflect.DeepEqual(meta.Tags, []string{"newtag", "second"}) {
		t.Fatalf("current meta = %+v", meta)
	}
	wantBlocks := []model.BlockMeta{
		{ID: "block-a", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorA, UpdatedAt: t1},
		{ID: "block-b", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorB, UpdatedAt: t2},
		{ID: "block-c", Type: model.BlockParagraph, CreatedBy: authorB, CreatedAt: t2, UpdatedBy: authorB, UpdatedAt: t2},
	}
	if !reflect.DeepEqual(meta.Blocks, wantBlocks) {
		t.Fatalf("block metas = %+v\nwant %+v", meta.Blocks, wantBlocks)
	}

	// History keeps the removed block in revision 1.
	rev1, err := env.svc.GetRevision("page/article", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(rev1.Snapshot.Content, "Delta to remove") || len(rev1.Snapshot.Meta.Blocks) != 3 {
		t.Fatalf("revision 1 modified: %+v", rev1.Snapshot)
	}
	hist, err := env.svc.History("page/article")
	if err != nil || len(hist) != 2 || hist[0].Revision != 2 || hist[1].Revision != 1 {
		t.Fatalf("history = %+v, %v", hist, err)
	}

	// Indexes updated after publish.
	view, err := env.svc.GetPage("page/article")
	if err != nil {
		t.Fatal(err)
	}
	if view.Record.Title != "Title Two" || view.Record.Revision != 2 ||
		!reflect.DeepEqual(view.Record.Blocks, wantBlocks) {
		t.Fatalf("indexed record = %+v", view.Record)
	}
	if !contains(string(view.HTML), "Beta changed") || !contains(string(view.HTML), "Gamma new") ||
		contains(string(view.HTML), "Delta to remove") {
		t.Fatalf("current HTML = %s", view.HTML)
	}
	if len(env.svc.Search("oldtag", 10)) != 0 {
		t.Fatal("old tag still searchable")
	}
	if hits := env.svc.Search("newtag", 10); len(hits) != 1 || hits[0].Path != "page/article" {
		t.Fatalf("new tag search = %+v", hits)
	}
	if bl := env.svc.Backlinks("target-one"); len(bl) != 1 || bl[0].Path != "page/article" {
		t.Fatalf("backlinks target-one = %+v", bl)
	}
	if bl := env.svc.Backlinks("target-two"); len(bl) != 1 || bl[0].Path != "page/article" {
		t.Fatalf("backlinks target-two = %+v", bl)
	}
	rec, _ := env.svc.GetByPath("page/article")
	if !reflect.DeepEqual(rec.Outgoing, []string{"target-one", "target-two"}) {
		t.Fatalf("outgoing = %+v", rec.Outgoing)
	}

	statsA := env.svc.AuthorStats(authorA)
	if statsA.CreatedBlocks != 3 || statsA.PublishedChanges != 3 || statsA.UniqueEditedBlocks != 3 || statsA.CurrentBlocks != 2 {
		t.Fatalf("stats A = %+v", statsA)
	}
	statsB := env.svc.AuthorStats(authorB)
	if statsB.CreatedBlocks != 1 || statsB.PublishedChanges != 3 || statsB.UniqueEditedBlocks != 3 || statsB.CurrentBlocks != 1 {
		t.Fatalf("stats B = %+v", statsB)
	}

	// Restart reproduces the same indexes from files.
	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatal(err)
	}
	if st := svc.AuthorStats(authorB); st != statsB {
		t.Fatalf("restarted stats B = %+v, want %+v", st, statsB)
	}
	if bl := svc.Backlinks("target-two"); len(bl) != 1 || bl[0].Path != "page/article" {
		t.Fatalf("restarted backlinks = %+v", bl)
	}
	if hits := svc.Search("newtag", 10); len(hits) != 1 || hits[0].Path != "page/article" {
		t.Fatalf("restarted search = %+v", hits)
	}
}

func TestPublishValidationMismatchAndLocks(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "pub/check", authorA, "Original", []string{"t"}, buildDoc(para("block-1", "body")))
	sess := openEditor(t, env.svc, "pub/check", authorB)
	origDraft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	beforeRecord, _ := env.svc.GetByPath("pub/check")

	// Stale version.
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion+5,
		sess.Title, sess.Tags, sess.Content); !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("stale draft version error = %v", err)
	}
	// Request differs from saved draft.
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		"Different", sess.Tags, sess.Content); !errors.Is(err, ErrDraftMismatch) {
		t.Fatalf("title mismatch error = %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		sess.Title, []string{"other"}, sess.Content); !errors.Is(err, ErrDraftMismatch) {
		t.Fatalf("tags mismatch error = %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		sess.Title, sess.Tags, buildDoc(para("block-1", "unsaved"))); !errors.Is(err, ErrDraftMismatch) {
		t.Fatalf("content mismatch error = %v", err)
	}
	// Invalid content/title.
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		sess.Title, sess.Tags, "not a marker document"); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("invalid content error = %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		"   ", sess.Tags, sess.Content); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty title error = %v", err)
	}
	// Wrong token / author.
	if _, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong author error = %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, "bad-token", 1, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("wrong token error = %v", err)
	}
	// Expected revision mismatches draft state.
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 0, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content); !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("existing draft with expected 0 error = %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 2, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content); !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("existing draft with wrong base revision error = %v", err)
	}

	// Nothing was published or modified by the rejected requests.
	afterRecord, _ := env.svc.GetByPath("pub/check")
	if !reflect.DeepEqual(afterRecord, beforeRecord) {
		t.Fatalf("index changed after rejected publish:\nbefore=%+v\nafter=%+v", beforeRecord, afterRecord)
	}
	afterDraft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterDraft, origDraft) {
		t.Fatalf("draft changed after rejected publish: %+v", afterDraft)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); !ok {
		t.Fatal("lock lost after rejected publish")
	}

	// Save a new draft and then publish with mismatching request: rejected.
	saved := saveDraft(t, env.svc, sess, authorB, "Saved", []string{"t"}, buildDoc(para("block-1", "saved body")))
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, saved.DraftVersion,
		"Other", saved.Tags, saved.Content); !errors.Is(err, ErrDraftMismatch) {
		t.Fatalf("post-save mismatch error = %v", err)
	}
	cur, err := env.pages.LoadCurrent("pub/check")
	if err != nil || cur.Revision != 1 {
		t.Fatalf("page revision changed: %+v, %v", cur, err)
	}

	// Expired lock is rejected and does not publish.
	env.clock.Advance(env.cfg.PageLockTTLDuration + time.Second)
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, saved.DraftVersion,
		saved.Title, saved.Tags, saved.Content); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("expired lock publish error = %v", err)
	}
	cur, err = env.pages.LoadCurrent("pub/check")
	if err != nil || cur.Revision != 1 {
		t.Fatalf("expired publish changed page: %+v, %v", cur, err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("expired lock still present")
	}
}

func TestPublishNewDraftStateMismatches(t *testing.T) {
	env := newTestEnv(t)
	sess, err := env.svc.StartNewPage("fresh/mismatch", authorA, "New")
	if err != nil {
		t.Fatal(err)
	}
	saved := saveDraft(t, env.svc, sess, authorA, "New", nil, buildDoc(para("block-1", "body")))
	if _, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 1, saved.DraftVersion,
		saved.Title, saved.Tags, saved.Content); !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("new draft with expectedRevision=1 error = %v", err)
	}
	exists, err := env.pages.HasPage("fresh/mismatch")
	if err != nil || exists {
		t.Fatalf("page unexpectedly created: %v, %v", exists, err)
	}
	if _, err := env.drafts.LoadDraft(sess.PageID); err != nil {
		t.Fatalf("draft should remain after rejected publish: %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); !ok {
		t.Fatal("lock should remain after rejected publish")
	}
}

func TestPublishRevisionConflictWithExternalChange(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "conflict/page", authorA, "Conflict", nil, buildDoc(para("block-1", "v1")))
	sess := openEditor(t, env.svc, "conflict/page", authorB)
	saved := saveDraft(t, env.svc, sess, authorB, "Conflict", nil, buildDoc(para("block-1", "v2 draft")))
	beforeRecord, _ := env.svc.GetByPath("conflict/page")

	// External publication of revision 2 (not reflected in the service index).
	cur, err := env.pages.LoadCurrent("conflict/page")
	if err != nil {
		t.Fatal(err)
	}
	meta2 := cur.Meta
	meta2.PublishedRevision = 2
	meta2.Title = "External V2"
	meta2.UpdatedAt = env.clock.Now()
	meta2.UpdatedBy = authorA
	if _, err := env.pages.PublishRevision("conflict/page", cur.Meta.PageID, 1, meta2, buildDoc(para("block-1", "external v2"))); err != nil {
		t.Fatal(err)
	}

	_, err = env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, saved.DraftVersion,
		saved.Title, saved.Tags, saved.Content)
	if !errors.Is(err, ErrRevisionConflict) || !errors.Is(err, ErrConflict) {
		t.Fatalf("Publish conflict error = %v", err)
	}
	// Disk keeps the external revision 2; index/draft/lock are untouched.
	current, err := env.pages.LoadCurrent("conflict/page")
	if err != nil || current.Revision != 2 || current.Meta.Title != "External V2" {
		t.Fatalf("external revision overwritten: %+v, %v", current, err)
	}
	afterRecord, _ := env.svc.GetByPath("conflict/page")
	if !reflect.DeepEqual(afterRecord, beforeRecord) {
		t.Fatalf("index changed on revision conflict: before=%+v after=%+v", beforeRecord, afterRecord)
	}
	storedDraft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if storedDraft.DraftVersion != saved.DraftVersion || storedDraft.Content != saved.Content {
		t.Fatalf("draft changed on conflict: %+v", storedDraft)
	}
	if info, ok := env.svc.LockStatus(sess.PageID); !ok || info.AuthorID != authorB {
		t.Fatalf("lock changed on conflict: %+v, %v", info, ok)
	}
}

func TestPublishStorageFailureLeavesIndexDraftLockIntact(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based write failure test cannot run as root")
	}

	t.Run("existing page", func(t *testing.T) {
		env := newTestEnv(t)
		publishNew(t, env.svc, "io/page", authorA, "IO", nil, buildDoc(para("block-1", "body v1")))
		sess := openEditor(t, env.svc, "io/page", authorB)
		saved := saveDraft(t, env.svc, sess, authorB, "IO", nil, buildDoc(para("block-1", "draft v2")))
		beforeRecord, _ := env.svc.GetByPath("io/page")
		beforeStats := env.svc.AuthorStats(authorA)
		beforeDraft, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		beforeLock, ok := env.svc.LockStatus(sess.PageID)
		if !ok {
			t.Fatal("missing lock before publish")
		}

		pageDir := filepath.Join(env.dir, "pages", "io", "page")
		if err := os.Chmod(pageDir, 0o555); err != nil {
			t.Fatal(err)
		}
		var restored bool
		restore := func() {
			if !restored {
				_ = os.Chmod(pageDir, 0o755)
				restored = true
			}
		}
		t.Cleanup(restore)

		_, err = env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, saved.DraftVersion,
			saved.Title, saved.Tags, saved.Content)
		if err == nil {
			t.Fatal("Publish to read-only page dir unexpectedly succeeded")
		}
		restore()

		// Index untouched.
		afterRecord, _ := env.svc.GetByPath("io/page")
		if !reflect.DeepEqual(afterRecord, beforeRecord) {
			t.Fatalf("index changed after failed storage write: before=%+v after=%+v", beforeRecord, afterRecord)
		}
		if st := env.svc.AuthorStats(authorA); st != beforeStats {
			t.Fatalf("stats changed after failed storage write: %+v -> %+v", beforeStats, st)
		}
		if hits := env.svc.Search("draft v2", 10); len(hits) != 0 {
			t.Fatalf("failed content leaked into search: %+v", hits)
		}
		// Draft untouched.
		afterDraft, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(afterDraft, beforeDraft) {
			t.Fatalf("draft changed: before=%+v after=%+v", beforeDraft, afterDraft)
		}
		// Lock untouched.
		afterLock, ok := env.svc.LockStatus(sess.PageID)
		if !ok || afterLock != beforeLock {
			t.Fatalf("lock changed: before=%+v after=%+v ok=%v", beforeLock, afterLock, ok)
		}
		if exp, err := env.svc.Heartbeat(sess.PageID, sess.LockToken); err != nil || !exp.Equal(beforeLock.ExpiresAt) {
			t.Fatalf("heartbeat after failed publish = %v, %v", exp, err)
		}
		// Storage still at revision 1 and no revision 2 directory.
		cur, err := env.pages.LoadCurrent("io/page")
		if err != nil || cur.Revision != 1 {
			t.Fatalf("page changed after failed write: %+v, %v", cur, err)
		}
		if _, err := os.Stat(filepath.Join(pageDir, "revisions", "000002")); !os.IsNotExist(err) {
			t.Fatalf("revision 000002 exists after failed write: %v", err)
		}
	})

	t.Run("new page", func(t *testing.T) {
		env := newTestEnv(t)
		sess, err := env.svc.StartNewPage("io/fresh", authorA, "New IO")
		if err != nil {
			t.Fatal(err)
		}
		saved := saveDraft(t, env.svc, sess, authorA, "New IO", nil, buildDoc(para("block-1", "new body")))
		beforeDraft, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		beforeLock, ok := env.svc.LockStatus(sess.PageID)
		if !ok {
			t.Fatal("missing lock before publish")
		}

		pagesDir := filepath.Join(env.dir, "pages")
		if err := os.Chmod(pagesDir, 0o555); err != nil {
			t.Fatal(err)
		}
		var restored bool
		restore := func() {
			if !restored {
				_ = os.Chmod(pagesDir, 0o755)
				restored = true
			}
		}
		t.Cleanup(restore)

		_, err = env.svc.Publish(authorA, sess.PageID, sess.LockToken, 0, saved.DraftVersion,
			saved.Title, saved.Tags, saved.Content)
		if err == nil {
			t.Fatal("Publish new page to read-only pages dir unexpectedly succeeded")
		}
		restore()

		if len(env.svc.AllPages()) != 0 {
			t.Fatalf("index changed after failed new page publish: %+v", env.svc.AllPages())
		}
		if exists, err := env.pages.HasPage("io/fresh"); err != nil || exists {
			t.Fatalf("page exists after failed publish: %v, %v", exists, err)
		}
		afterDraft, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(afterDraft, beforeDraft) {
			t.Fatalf("draft changed: before=%+v after=%+v", beforeDraft, afterDraft)
		}
		afterLock, ok := env.svc.LockStatus(sess.PageID)
		if !ok || afterLock != beforeLock {
			t.Fatalf("lock changed: before=%+v after=%+v ok=%v", beforeLock, afterLock, ok)
		}
	})
}

func TestIndexApplyFailureRebuildsFromFiles(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "a/page", authorA, "A", nil, buildDoc(para("block-1", "a")))
	publishNew(t, env.svc, "b/page", authorB, "B", nil, buildDoc(para("block-1", "b")))
	if err := env.svc.Load(); err != nil {
		t.Fatal(err)
	}
	// Force ApplyRevision to fail with a path conflict against a different
	// page ID, then verify applyPublishedLocked rebuilds the index from files.
	conflictMeta := model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            "page-conflict123456",
		Path:              "a/page",
		Title:             "Conflict",
		CreatedAt:         env.clock.Now(),
		UpdatedAt:         env.clock.Now(),
		CreatedBy:         authorA,
		UpdatedBy:         authorA,
		PublishedRevision: 1,
		Tags:              []string{},
		Blocks:            []model.BlockMeta{},
		Assets:            []string{},
	}
	doc, err := markdown.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	err = env.svc.applyPublishedLocked(conflictMeta, doc)
	if err == nil {
		t.Fatal("expected index apply error")
	}
	// Rebuilt index reflects files, not the conflicting metadata.
	if rec, ok := env.svc.GetByPath("a/page"); !ok || rec.PageID == conflictMeta.PageID || rec.Title != "A" {
		t.Fatalf("index not rebuilt from files: %+v, %v", rec, ok)
	}
	if len(env.svc.AllPages()) != 2 {
		t.Fatalf("pages after rebuild = %+v", env.svc.AllPages())
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
