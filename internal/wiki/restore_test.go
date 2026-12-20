package wiki

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

func TestRestoreCreatesNewRevisionAndMetadata(t *testing.T) {
	env := newTestEnv(t)
	t1 := env.clock.Now()
	content1 := buildDoc(
		para("block-a", "Alpha stays"),
		para("block-b", "Beta original [[target-v1]]"),
		para("block-d", "Delta restored"),
	)
	res1 := publishNew(t, env.svc, "versions/page", authorA, "Title V1", []string{"v1"}, content1)

	env.clock.Advance(time.Hour)
	t2 := env.clock.Now()
	sess := openEditor(t, env.svc, "versions/page", authorB)
	content2 := buildDoc(
		para("block-a", "Alpha stays"),
		para("block-b", "Beta changed [[target-v2]]"),
		para("block-c", "Char extra"),
	)
	draft2 := saveDraft(t, env.svc, sess, authorB, "Title V2", []string{"v2"}, content2)
	res2, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, draft2.DraftVersion,
		draft2.Title, draft2.Tags, draft2.Content)
	if err != nil {
		t.Fatalf("Publish rev2: %v", err)
	}
	if res2.Revision != 2 {
		t.Fatalf("rev2 = %+v", res2)
	}

	// A stale draft without a lock must be deleted by Restore.
	staleDraft := model.Draft{
		SchemaVersion: model.SchemaVersion,
		PageID:        res1.PageID,
		Path:          "versions/page",
		Title:         "Stale Draft",
		Tags:          []string{},
		BaseRevision:  2,
		DraftVersion:  3,
		Content:       buildDoc(para("block-a", "draft content")),
		UpdatedAt:     t2,
		UpdatedBy:     authorB,
		IsNew:         false,
	}
	if err := env.drafts.SaveDraft(staleDraft); err != nil {
		t.Fatalf("SaveDraft stale: %v", err)
	}

	env.clock.Advance(time.Hour)
	t3 := env.clock.Now()
	restored, err := env.svc.Restore("versions/page", 1, authorC, 2)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.PageID != res1.PageID || restored.Path != "versions/page" ||
		restored.Revision != 3 || restored.URL != "/versions/page" {
		t.Fatalf("Restore result = %+v", restored)
	}

	current, err := env.pages.LoadCurrent("versions/page")
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 3 || current.Content != cleanContent(content1) || current.Meta.Title != "Title V1" ||
		!reflect.DeepEqual(current.Meta.Tags, []string{"v1"}) ||
		!current.Meta.CreatedAt.Equal(t1) || current.Meta.CreatedBy != authorA ||
		!current.Meta.UpdatedAt.Equal(t3) || current.Meta.UpdatedBy != authorC ||
		current.Meta.PublishedRevision != 3 || current.Meta.PageID != res1.PageID {
		t.Fatalf("restored snapshot = %+v", current)
	}
	wantBlocks := []model.BlockMeta{
		{ID: "block-a", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorA, UpdatedAt: t1},
		{ID: "block-b", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorC, UpdatedAt: t3},
		{ID: "block-d", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorC, UpdatedAt: t3},
	}
	if !reflect.DeepEqual(current.Meta.Blocks, wantBlocks) {
		t.Fatalf("restored blocks = %+v\nwant %+v", current.Meta.Blocks, wantBlocks)
	}

	// Newer revisions remain intact in history.
	rev2, err := env.svc.GetRevision("versions/page", 2)
	if err != nil {
		t.Fatalf("GetRevision 2: %v", err)
	}
	if rev2.Snapshot.Meta.Title != "Title V2" || rev2.Snapshot.Content != cleanContent(content2) {
		t.Fatalf("revision 2 overwritten: %+v", rev2.Snapshot)
	}
	hist, err := env.svc.History("versions/page")
	if err != nil || len(hist) != 3 || hist[0].Revision != 3 || hist[1].Revision != 2 || hist[2].Revision != 1 {
		t.Fatalf("History = %+v, %v", hist, err)
	}
	rev3View, err := env.svc.GetRevision("versions/page", 3)
	if err != nil || rev3View.CurrentRevision != 3 || !contains(string(rev3View.HTML), "Beta original") {
		t.Fatalf("revision 3 view = %+v, %v", rev3View, err)
	}

	// Draft deleted by restore.
	if _, err := env.drafts.LoadDraft(res1.PageID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("stale draft not deleted: %v", err)
	}

	// Indexes/search/backlinks updated.
	view, err := env.svc.GetPage("versions/page")
	if err != nil {
		t.Fatal(err)
	}
	if view.Record.Revision != 3 || view.Record.Title != "Title V1" ||
		!reflect.DeepEqual(view.Record.Blocks, wantBlocks) {
		t.Fatalf("restored record = %+v", view.Record)
	}
	if !contains(string(view.HTML), "Delta restored") || contains(string(view.HTML), "Char extra") {
		t.Fatalf("restored HTML = %s", view.HTML)
	}
	if len(env.svc.Search("Title V2", 10)) != 0 {
		t.Fatal("old title still searchable after restore")
	}
	if hits := env.svc.Search("v1", 10); len(hits) != 1 || hits[0].Path != "versions/page" {
		t.Fatalf("restored tag search = %+v", hits)
	}
	if hits := env.svc.Search("Delta restored", 10); len(hits) != 1 || hits[0].Path != "versions/page" {
		t.Fatalf("restored content search = %+v", hits)
	}
	if len(env.svc.Search("Char extra", 10)) != 0 {
		t.Fatal("removed content still searchable after restore")
	}
	if bl := env.svc.Backlinks("target-v1"); len(bl) != 1 || bl[0].Path != "versions/page" {
		t.Fatalf("backlinks target-v1 = %+v", bl)
	}
	if bl := env.svc.Backlinks("target-v2"); len(bl) != 0 {
		t.Fatalf("backlinks target-v2 = %+v", bl)
	}

	statsC := env.svc.AuthorStats(authorC)
	if statsC.CreatedBlocks != 0 || statsC.PublishedChanges != 3 || statsC.UniqueEditedBlocks != 3 || statsC.CurrentBlocks != 0 {
		t.Fatalf("stats C = %+v", statsC)
	}
	statsA := env.svc.AuthorStats(authorA)
	if statsA.CreatedBlocks != 3 || statsA.PublishedChanges != 3 || statsA.CurrentBlocks != 3 {
		t.Fatalf("stats A = %+v", statsA)
	}

	if data := readCacheFile(t, env.dir, "pages.json"); !contains(string(data), `"title": "Title V1"`) {
		t.Fatalf("cache not refreshed after restore: %s", data)
	}

	// Restart rebuilds identical restored state.
	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatal(err)
	}
	restarted, err := svc.GetPage("versions/page")
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Record.Revision != 3 || !reflect.DeepEqual(restarted.Record.Blocks, wantBlocks) {
		t.Fatalf("restarted restored record = %+v", restarted.Record)
	}
}

func TestRestoreRejections(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "versions/check", authorA, "R1", nil, buildDoc(para("block-1", "one")))
	sess := openEditor(t, env.svc, "versions/check", authorB)
	saveDraft(t, env.svc, sess, authorB, "R2", nil, buildDoc(para("block-1", "two")))
	publishDraft(t, env.svc, sess, authorB, 1)
	before, ok := env.svc.GetByPath("versions/check")
	if !ok {
		t.Fatal("missing indexed page before restore rejections")
	}

	// Active lock rejects restore with LockedError carrying info.
	lockedSess := openEditor(t, env.svc, "versions/check", authorA)
	_, err := env.svc.Restore("versions/check", 1, authorC, 2)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("Restore with active lock error = %v", err)
	}
	var lockedErr *LockedError
	if !errors.As(err, &lockedErr) || lockedErr.Lock.AuthorID != authorA || lockedErr.Lock.Path != "versions/check" {
		t.Fatalf("LockedError = %+v", lockedErr)
	}
	if cur, err := env.pages.LoadCurrent("versions/check"); err != nil || cur.Revision != 2 {
		t.Fatalf("locked restore changed page: %+v, %v", cur, err)
	}
	if _, err := env.drafts.LoadDraft(lockedSess.PageID); err != nil {
		t.Fatalf("locked restore deleted draft: %v", err)
	}
	if err := env.svc.ReleaseLock(lockedSess.PageID, lockedSess.LockToken); err != nil {
		t.Fatal(err)
	}

	// Wrong expected revision.
	if _, err := env.svc.Restore("versions/check", 1, authorC, 1); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("Restore wrong expected revision error = %v", err)
	}
	// Missing revision.
	if _, err := env.svc.Restore("versions/check", 99, authorC, 2); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("Restore missing revision error = %v", err)
	}
	if _, err := env.svc.Restore("versions/check", 0, authorC, 2); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("Restore revision 0 error = %v", err)
	}
	// Restoring the current revision.
	if _, err := env.svc.Restore("versions/check", 2, authorC, 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("Restore current revision error = %v", err)
	}
	// Missing page and invalid path.
	if _, err := env.svc.Restore("missing/page", 1, authorC, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Restore missing page error = %v", err)
	}
	if _, err := env.svc.Restore("../escape", 1, authorC, 1); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Restore invalid path error = %v", err)
	}

	// No state changed by rejected restores.
	cur, err := env.pages.LoadCurrent("versions/check")
	if err != nil || cur.Revision != 2 || cur.Meta.Title != "R2" {
		t.Fatalf("page changed after rejected restores: %+v, %v", cur, err)
	}
	after, _ := env.svc.GetByPath("versions/check")
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("index changed after rejected restores: before=%+v after=%+v", before, after)
	}

	// An expired lock does not block restore.
	expiring := openEditor(t, env.svc, "versions/check", authorA)
	if _, ok := env.svc.LockStatus(expiring.PageID); !ok {
		t.Fatal("expected active lock")
	}
	env.clock.Advance(env.cfg.PageLockTTLDuration + time.Second)
	res, err := env.svc.Restore("versions/check", 1, authorC, 2)
	if err != nil {
		t.Fatalf("Restore with expired lock: %v", err)
	}
	if res.Revision != 3 {
		t.Fatalf("restored revision = %d, want 3", res.Revision)
	}
	if _, ok := env.svc.LockStatus(expiring.PageID); ok {
		t.Fatal("expired lock still present after restore")
	}
}

func TestRestoreCorruptTargetRevision(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "versions/corrupt", authorA, "C1", nil, buildDoc(para("block-1", "one")))
	sess := openEditor(t, env.svc, "versions/corrupt", authorB)
	saveDraft(t, env.svc, sess, authorB, "C2", nil, buildDoc(para("block-1", "two")))
	publishDraft(t, env.svc, sess, authorB, 1)

	rev1Path := filepath.Join(env.dir, "pages", "versions", "corrupt", "revisions", "000001", "page.md")
	if err := os.WriteFile(rev1Path, []byte("```go\nunterminated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Restore("versions/corrupt", 1, authorC, 2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Restore corrupt target error = %v", err)
	}
	cur, err := env.pages.LoadCurrent("versions/corrupt")
	if err != nil || cur.Revision != 2 {
		t.Fatalf("corrupt restore changed current page: %+v, %v", cur, err)
	}
}
