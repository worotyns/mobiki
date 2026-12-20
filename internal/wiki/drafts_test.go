package wiki

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
)

func TestSaveDraftNormalizationVersionAndTTL(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "draft/page", authorA, "Original", []string{"tag1"},
		buildDoc(para("block-1", "hello world")))
	t0 := env.clock.Now()
	ttl := env.cfg.PageLockTTLDuration

	sess := openEditor(t, env.svc, "draft/page", authorB)
	if !sess.LockExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("initial expiry = %v", sess.LockExpiresAt)
	}

	// Real change after 2 minutes: normalizes fields, bumps version, extends TTL.
	env.clock.Advance(2 * time.Minute)
	t1 := env.clock.Now()
	rawContent := "\r\n\r\n<!-- block:block-1 -->\r\nhello world\r\n\r\n"
	draft, expires, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"  New Title  ", []string{"  one ", "one", "", " two "}, rawContent)
	if err != nil {
		t.Fatalf("SaveDraft real change: %v", err)
	}
	if draft.DraftVersion != 2 || draft.Title != "New Title" ||
		!slicesEqualStrings(draft.Tags, []string{"one", "two"}) ||
		draft.Content != "hello world\n" ||
		!slicesEqualStrings(draft.BlockIDs, []string{"block-1"}) ||
		!draft.UpdatedAt.Equal(t1) || draft.UpdatedBy != authorB || !expires.Equal(t1.Add(ttl)) {
		t.Fatalf("draft after real change = %+v expires=%v", draft, expires)
	}
	// Reopen to verify persisted TTL and pick up the new draft version.
	sess = openEditor(t, env.svc, "draft/page", authorB)
	if !sess.LockExpiresAt.Equal(t1.Add(ttl)) || sess.DraftVersion != 2 {
		t.Fatalf("reopened session = %+v", sess)
	}

	// Advance time, then save identical normalized values: no version bump and
	// no TTL extension.
	env.clock.Advance(3 * time.Minute)
	sameContent := "\n<!-- block:block-1 -->\nhello world\n\n"
	draft2, expires2, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		" New Title ", []string{"one", " two ", "one"}, sameContent)
	if err != nil {
		t.Fatalf("SaveDraft identical: %v", err)
	}
	if draft2.DraftVersion != 2 || !draft2.UpdatedAt.Equal(t1) || draft2.UpdatedBy != authorB {
		t.Fatalf("identical save modified draft: %+v", draft2)
	}
	if !expires2.Equal(sess.LockExpiresAt) {
		t.Fatalf("identical save extended TTL: %v -> %v", sess.LockExpiresAt, expires2)
	}
	info, ok := env.svc.LockStatus(sess.PageID)
	if !ok || !info.ExpiresAt.Equal(t1.Add(ttl)) {
		t.Fatalf("lock TTL changed by identical save: %+v, %v", info, ok)
	}
	hbExpiry, err := env.svc.Heartbeat(sess.PageID, sess.LockToken)
	if err != nil || !hbExpiry.Equal(t1.Add(ttl)) {
		t.Fatalf("heartbeat = %v, %v", hbExpiry, err)
	}

	// Subsequent real change extends from the new now.
	env.clock.Advance(3 * time.Minute)
	t2 := env.clock.Now()
	draft3, expires3, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"New Title", []string{"one", "two"}, buildDoc(para("block-1", "changed body")))
	if err != nil {
		t.Fatalf("SaveDraft second change: %v", err)
	}
	if draft3.DraftVersion != 3 || draft3.UpdatedBy != authorB || !draft3.UpdatedAt.Equal(t2) || !expires3.Equal(t2.Add(ttl)) ||
		!slicesEqualStrings(draft3.BlockIDs, []string{"block-1"}) {
		t.Fatalf("second change draft = %+v expires=%v", draft3, expires3)
	}

	// The persisted draft matches the last save.
	stored, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if stored.DraftVersion != 3 || stored.Content != "changed body\n" || stored.Title != "New Title" || !slicesEqualStrings(stored.BlockIDs, []string{"block-1"}) {
		t.Fatalf("stored draft = %+v", stored)
	}
}

func TestSaveDraftValidationAndErrors(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "valid/page", authorA, "Valid", nil, buildDoc(para("block-1", "body")))
	sess := openEditor(t, env.svc, "valid/page", authorA)
	saveDraft(t, env.svc, sess, authorA, "Valid", nil, buildDoc(para("block-1", "body")))
	// The draft starts identical to the published page (version 1). Perform one
	// real save to establish version 2 for the stale-version test below.
	saveDraft(t, env.svc, sess, authorA, "Valid", nil, buildDoc(para("block-1", "body 2")))
	if sess.DraftVersion != 2 {
		t.Fatalf("draft version = %d, want 2", sess.DraftVersion)
	}
	before, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}

	invalidContents := []string{
		"```go\nunterminated",
		"<!-- block:dup -->\na\n\n<!-- block:dup -->\nb\n",
		"<!-- block:block-1 -->\n[bad](javascript:alert(1))\n",
		"<!-- block:block-1 -->\n![bad](https://evil.example/x.png)\n",
	}
	for i, content := range invalidContents {
		_, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion, "Valid", nil, content)
		if !errors.Is(err, ErrInvalidDocument) {
			t.Fatalf("invalid content case %d error = %v", i, err)
		}
	}

	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		strings.Repeat("x", 201), nil, buildDoc(para("block-1", "body 2"))); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("long title error = %v", err)
	}
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Valid", []string{strings.Repeat("t", 51)}, buildDoc(para("block-1", "body 2"))); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("long tag error = %v", err)
	}
	tooManyTags := make([]string, 21)
	for i := range tooManyTags {
		tooManyTags[i] = "tag" + string(rune('a'+i))
	}
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Valid", tooManyTags, buildDoc(para("block-1", "body 2"))); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("too many tags error = %v", err)
	}
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion-1,
		"Valid", nil, buildDoc(para("block-1", "body 3"))); !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("stale baseDraftVersion error = %v", err)
	}
	// Empty title is allowed in drafts.
	emptyTitle, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"   ", nil, buildDoc(para("block-1", "body 3")))
	if err != nil || emptyTitle.Title != "" || emptyTitle.DraftVersion != 3 {
		t.Fatalf("empty draft title save = %+v, %v", emptyTitle, err)
	}

	// None of the rejected saves altered the stored draft version/content/expiry
	// beyond the successful empty-title save.
	after, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if after.DraftVersion != 3 || after.Title != "" || after.Content != "body 3\n" || !slicesEqualStrings(after.BlockIDs, []string{"block-1"}) {
		t.Fatalf("draft after errors = %+v", after)
	}
	if before.DraftVersion != 2 {
		t.Fatalf("unexpected before version: %d", before.DraftVersion)
	}
}

func TestSaveDraftStaleVersionAndTokenRotation(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "rot/page", authorA, "Rot", nil, buildDoc(para("block-1", "body")))
	sess := openEditor(t, env.svc, "rot/page", authorA)
	draft1 := saveDraft(t, env.svc, sess, authorA, "Rot", nil, buildDoc(para("block-1", "body 2")))
	if draft1.DraftVersion != 2 {
		t.Fatalf("version = %d", draft1.DraftVersion)
	}
	// Simulate another session/tab refreshing the lock for the same author.
	session2 := openEditor(t, env.svc, "rot/page", authorA)
	if session2.LockToken == sess.LockToken {
		t.Fatal("token did not rotate")
	}
	// Delayed autosave from the first session must be rejected.
	_, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, draft1.DraftVersion,
		"Delayed", nil, buildDoc(para("block-1", "delayed content")))
	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("delayed autosave error = %v", err)
	}
	stored, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.DraftVersion != 2 || stored.Title != "Rot" || stored.Content != "body 2\n" {
		t.Fatalf("delayed autosave modified draft: %+v", stored)
	}
	// Current session continues with the next version.
	if _, _, err := env.svc.SaveDraft(authorA, session2.PageID, session2.LockToken, session2.DraftVersion,
		"Rot", nil, buildDoc(para("block-1", "body 3"))); err != nil {
		t.Fatalf("current session save failed: %v", err)
	}
}

func TestSaveDraftExpiredAndMissingLock(t *testing.T) {
	env := newTestEnv(t)
	sess, err := env.svc.StartNewPage("exp/fresh", authorA, "Exp")
	if err != nil {
		t.Fatal(err)
	}
	env.clock.Advance(env.cfg.PageLockTTLDuration + time.Second)
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Exp", nil, buildDoc(para("block-1", "late"))); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("expired SaveDraft error = %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("expired save did not remove lock")
	}
	draft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if draft.DraftVersion != 1 || draft.Content != "" {
		t.Fatalf("expired save modified draft: %+v", draft)
	}
	// No lock at all.
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, "token", 1, "Exp", nil, ""); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("missing lock SaveDraft error = %v", err)
	}
}

func TestSaveDraftBaseRevisionConflicts(t *testing.T) {
	t.Run("existing page published meanwhile", func(t *testing.T) {
		env := newTestEnv(t)
		publishNew(t, env.svc, "base/page", authorA, "Base", nil, buildDoc(para("block-1", "v1")))
		sess := openEditor(t, env.svc, "base/page", authorB)
		saveDraft(t, env.svc, sess, authorB, "Draft", nil, buildDoc(para("block-1", "draft")))
		before, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		// Publish revision 2 through storage directly (as if another process).
		cur, err := env.pages.LoadCurrent("base/page")
		if err != nil {
			t.Fatal(err)
		}
		meta2 := cur.Meta
		meta2.PublishedRevision = 2
		meta2.Title = "Published V2"
		meta2.UpdatedAt = env.clock.Now()
		meta2.UpdatedBy = authorA
		if _, err := env.pages.PublishRevision("base/page", cur.Meta.PageID, 1, meta2, buildDoc(para("block-1", "v2"))); err != nil {
			t.Fatal(err)
		}
		_, _, err = env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
			"Draft", nil, buildDoc(para("block-1", "newer draft")))
		if !errors.Is(err, ErrDraftConflict) {
			t.Fatalf("SaveDraft stale base revision error = %v", err)
		}
		after, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		if after.DraftVersion != before.DraftVersion || after.Content != before.Content {
			t.Fatalf("stale base save modified draft: before=%+v after=%+v", before, after)
		}
	})

	t.Run("new page published meanwhile", func(t *testing.T) {
		env := newTestEnv(t)
		sess, err := env.svc.StartNewPage("fresh/race", authorA, "Race")
		if err != nil {
			t.Fatal(err)
		}
		t0 := env.clock.Now()
		meta := model.PageMeta{
			SchemaVersion:     model.SchemaVersion,
			PageID:            "page-race1234567890",
			Path:              "fresh/race",
			Title:             "Race",
			CreatedAt:         t0,
			UpdatedAt:         t0,
			CreatedBy:         authorB,
			UpdatedBy:         authorB,
			PublishedRevision: 1,
			Tags:              []string{},
			Blocks:            []model.BlockMeta{},
			Assets:            []string{},
		}
		if _, err := env.pages.CreatePage("fresh/race", meta.PageID, meta, ""); err != nil {
			t.Fatal(err)
		}
		_, _, err = env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
			"Race", nil, buildDoc(para("block-1", "late")))
		if !errors.Is(err, ErrDraftConflict) {
			t.Fatalf("SaveDraft published new page error = %v", err)
		}
		draft, err := env.drafts.LoadDraft(sess.PageID)
		if err != nil {
			t.Fatal(err)
		}
		if draft.DraftVersion != 1 || draft.Content != "" {
			t.Fatalf("conflicting new-page draft modified: %+v", draft)
		}
	})
}

func TestSaveDraftStorageFailureDoesNotExtendTTL(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based write failure test cannot run as root")
	}
	env := newTestEnv(t)
	publishNew(t, env.svc, "iofail/page", authorA, "IO", nil, buildDoc(para("block-1", "v1")))
	sess := openEditor(t, env.svc, "iofail/page", authorB)
	saved := saveDraft(t, env.svc, sess, authorB, "IO", nil, buildDoc(para("block-1", "v2")))
	if saved.DraftVersion != 2 {
		t.Fatalf("version = %d", saved.DraftVersion)
	}
	oldExpiry := sess.LockExpiresAt
	env.clock.Advance(4 * time.Minute)

	draftsDir := filepath.Join(env.dir, "drafts")
	oldMode := os.FileMode(0o755)
	if fi, err := os.Stat(draftsDir); err == nil {
		oldMode = fi.Mode().Perm()
	}
	if err := os.Chmod(draftsDir, 0o555); err != nil {
		t.Fatalf("chmod drafts dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(draftsDir, oldMode) })

	_, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"IO", nil, buildDoc(para("block-1", "v3")))
	if err == nil {
		t.Fatal("SaveDraft with read-only drafts dir unexpectedly succeeded")
	}
	info, ok := env.svc.LockStatus(sess.PageID)
	if !ok || !info.ExpiresAt.Equal(oldExpiry) {
		t.Fatalf("failed save extended TTL: old=%v info=%+v ok=%v", oldExpiry, info, ok)
	}
	stored, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.DraftVersion != 2 || stored.Content != "v2\n" {
		t.Fatalf("failed save modified draft: %+v", stored)
	}

	if err := os.Chmod(draftsDir, oldMode); err != nil {
		t.Fatalf("restore drafts dir perms: %v", err)
	}
	// After the storage recovers, a real save works and extends TTL from now.
	now := env.clock.Now()
	updated, expires, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"IO", nil, buildDoc(para("block-1", "v3")))
	if err != nil {
		t.Fatalf("SaveDraft after recovery: %v", err)
	}
	if updated.DraftVersion != 3 || !expires.Equal(now.Add(env.cfg.PageLockTTLDuration)) {
		t.Fatalf("recovered save = %+v expires=%v", updated, expires)
	}
}
