package wiki

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
)

func TestOpenEditorExistingPageLocksAndResume(t *testing.T) {
	env := newTestEnv(t)
	if err := env.svc.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	res := publishNew(t, env.svc, "docs/article", authorA, "Edit Me", []string{"tag1"},
		buildDoc(para("block-1", "hello world")))
	t0 := env.clock.Now()
	ttl := env.cfg.PageLockTTLDuration

	sess := openEditor(t, env.svc, "docs/article", authorB)
	if sess.PageID != res.PageID || sess.Path != "docs/article" || sess.Title != "Edit Me" ||
		len(sess.Tags) != 1 || sess.Tags[0] != "tag1" || sess.Content != "hello world\n" || !slicesEqualStrings(sess.BlockIDs, []string{"block-1"}) ||
		sess.BaseRevision != 1 || sess.DraftVersion != 1 || sess.IsNew {
		t.Fatalf("unexpected session: %+v", sess)
	}
	if sess.LockToken == "" || len(sess.LockToken) < 40 {
		t.Fatalf("lock token looks wrong: %q", sess.LockToken)
	}
	if !sess.LockExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("LockExpiresAt = %v, want %v", sess.LockExpiresAt, t0.Add(ttl))
	}
	// Service stores only a hash, not the plaintext token.
	entry := env.svc.locks[sess.PageID]
	if entry == nil || strings.Contains(string(entry.tokenHash[:]), sess.LockToken) {
		t.Fatalf("lock entry not stored as hash: %+v", entry)
	}

	info, ok := env.svc.LockStatus(sess.PageID)
	if !ok || info.PageID != sess.PageID || info.Path != "docs/article" || info.AuthorID != authorB ||
		!info.ExpiresAt.Equal(sess.LockExpiresAt) {
		t.Fatalf("LockStatus = %+v, %v", info, ok)
	}
	infoByPath, ok := env.svc.LockStatusByPath("docs/article")
	if !ok || infoByPath != info {
		t.Fatalf("LockStatusByPath = %+v, %v", infoByPath, ok)
	}
	if _, ok := env.svc.LockStatus("page-doesnotexist"); ok {
		t.Fatal("unexpected lock status for unknown page")
	}

	// Another author receives ErrLocked carrying LockInfo.
	_, err := env.svc.OpenEditor("docs/article", authorA)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("OpenEditor locked error = %v", err)
	}
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("expected *LockedError, got %T", err)
	}
	if locked.Lock.AuthorID != authorB || locked.Lock.PageID != sess.PageID || locked.Lock.Path != "docs/article" ||
		!locked.Lock.ExpiresAt.Equal(sess.LockExpiresAt) {
		t.Fatalf("LockedError info = %+v", locked.Lock)
	}

	// Same author refresh rotates the token and expiry.
	env.clock.Advance(time.Minute)
	refreshed := openEditor(t, env.svc, "docs/article", authorB)
	if refreshed.LockToken == sess.LockToken {
		t.Fatal("OpenEditor refresh must rotate the lock token")
	}
	if !refreshed.LockExpiresAt.Equal(env.clock.Now().Add(ttl)) {
		t.Fatalf("refreshed expiry = %v", refreshed.LockExpiresAt)
	}
	if _, err := env.svc.Heartbeat(sess.PageID, sess.LockToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("old token heartbeat error = %v", err)
	}
	if _, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion, "x", nil, buildDoc(para("block-1", "x"))); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("old token SaveDraft error = %v", err)
	}

	// Saving a draft and reopening resumes the draft content/version.
	saved, _, err := env.svc.SaveDraft(authorB, refreshed.PageID, refreshed.LockToken, refreshed.DraftVersion,
		"Changed Title", []string{"tag2"}, buildDoc(para("block-1", "changed body")))
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if saved.DraftVersion != 2 {
		t.Fatalf("DraftVersion = %d, want 2", saved.DraftVersion)
	}
	env.clock.Advance(2 * time.Minute)
	resumed := openEditor(t, env.svc, "docs/article", authorB)
	if resumed.DraftVersion != 2 || resumed.Title != "Changed Title" || resumed.Content != "changed body\n" || !slicesEqualStrings(resumed.BlockIDs, []string{"block-1"}) ||
		len(resumed.Tags) != 1 || resumed.Tags[0] != "tag2" || resumed.IsNew || resumed.BaseRevision != 1 {
		t.Fatalf("resumed session = %+v", resumed)
	}
	if resumed.LockToken == refreshed.LockToken {
		t.Fatal("token must rotate on resume")
	}

	// After TTL expiry, old token is rejected and another author can take over.
	env.clock.Advance(ttl + time.Second)
	if _, ok := env.svc.LockStatus(resumed.PageID); ok {
		t.Fatal("expired lock should be treated as absent")
	}
	if _, ok := env.svc.LockStatusByPath("docs/article"); ok {
		t.Fatal("expired lock by path should be absent")
	}
	if _, err := env.svc.Heartbeat(resumed.PageID, resumed.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("expired heartbeat error = %v", err)
	}
	taken := openEditor(t, env.svc, "docs/article", authorA)
	if taken.LockToken == "" || taken.DraftVersion != 2 || taken.Content != "changed body\n" {
		t.Fatalf("takeover session = %+v", taken)
	}
	info, ok = env.svc.LockStatus(taken.PageID)
	if !ok || info.AuthorID != authorA {
		t.Fatalf("takeover lock info = %+v, %v", info, ok)
	}

	// OpenEditor on a missing path returns ErrNotFound and creates nothing.
	if _, err := env.svc.OpenEditor("does/not/exist", authorA); !errors.Is(err, ErrNotFound) {
		t.Fatalf("OpenEditor missing error = %v", err)
	}
	exists, err := env.svc.PageExists("does/not/exist")
	if err != nil || exists {
		t.Fatalf("PageExists after OpenEditor missing = %v, %v", exists, err)
	}
	drafts, err := env.drafts.FindDraftsByPath("does/not/exist")
	if err != nil || len(drafts) != 0 {
		t.Fatalf("OpenEditor created drafts: %+v, %v", drafts, err)
	}
	if _, ok := env.svc.LockStatusByPath("does/not/exist"); ok {
		t.Fatal("OpenEditor created a lock for missing path")
	}
}

func TestOpenEditorStaleDraftCreatesFresh(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "stale", authorA, "V1", nil, buildDoc(para("block-1", "one")))
	sess := openEditor(t, env.svc, "stale", authorA)
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"V2 draft", nil, buildDoc(para("block-1", "two"))); err != nil {
		t.Fatal(err)
	}
	cur, err := env.pages.LoadCurrent("stale")
	if err != nil {
		t.Fatal(err)
	}
	meta2 := cur.Meta
	meta2.PublishedRevision = 2
	meta2.Title = "V2 published"
	meta2.UpdatedAt = env.clock.Now()
	meta2.UpdatedBy = authorA
	meta2.Blocks = []model.BlockMeta{{
		ID: "block-1", Type: model.BlockParagraph,
		CreatedBy: authorA, CreatedAt: cur.Meta.CreatedAt, UpdatedBy: authorA, UpdatedAt: env.clock.Now(),
	}}
	if _, err := env.pages.PublishRevision("stale", cur.Meta.PageID, 1, meta2, buildDoc(para("block-1", "two published"))); err != nil {
		t.Fatalf("external PublishRevision: %v", err)
	}

	// Same author still holds the lock; reopening resets the stale draft.
	fresh := openEditor(t, env.svc, "stale", authorA)
	if fresh.IsNew || fresh.BaseRevision != 2 || fresh.DraftVersion != 1 ||
		fresh.Title != "V2 published" || fresh.Content != buildDoc(para("block-1", "two published")) {
		t.Fatalf("fresh session = %+v", fresh)
	}
	// The fresh draft was persisted.
	draft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatalf("LoadDraft fresh: %v", err)
	}
	if draft.BaseRevision != 2 || draft.DraftVersion != 1 || draft.Title != "V2 published" {
		t.Fatalf("persisted fresh draft = %+v", draft)
	}
}

func TestStartNewPageAndDraftResume(t *testing.T) {
	env := newTestEnv(t)
	t0 := env.clock.Now()
	ttl := env.cfg.PageLockTTLDuration

	sess, err := env.svc.StartNewPage("fresh/page", authorA, "  New Page  ")
	if err != nil {
		t.Fatalf("StartNewPage: %v", err)
	}
	if sess.IsNew != true || sess.BaseRevision != 0 || sess.DraftVersion != 1 || sess.Title != "New Page" ||
		sess.Content != "" || len(sess.Tags) != 0 || sess.Path != "fresh/page" {
		t.Fatalf("new session = %+v", sess)
	}
	if !strings.HasPrefix(sess.PageID, "page-") {
		t.Fatalf("page id = %q", sess.PageID)
	}
	if !sess.LockExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("expiry = %v, want %v", sess.LockExpiresAt, t0.Add(ttl))
	}
	exists, err := env.pages.HasPage("fresh/page")
	if err != nil || exists {
		t.Fatalf("page should not exist before publish: %v, %v", exists, err)
	}
	draft, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if !draft.IsNew || draft.BaseRevision != 0 || draft.DraftVersion != 1 || draft.Path != "fresh/page" ||
		draft.Title != "New Page" || draft.UpdatedBy != authorA || !draft.UpdatedAt.Equal(t0) {
		t.Fatalf("draft = %+v", draft)
	}

	// Other author cannot open or start the same draft.
	if _, err := env.svc.OpenEditor("fresh/page", authorB); !errors.Is(err, ErrLocked) {
		t.Fatalf("OpenEditor other author error = %v", err)
	}
	if _, err := env.svc.StartNewPage("fresh/page", authorB, "Other"); !errors.Is(err, ErrLocked) {
		t.Fatalf("StartNewPage other author error = %v", err)
	}

	// Save draft then reopen via OpenEditor (rotates lock, resumes draft).
	saveDraft(t, env.svc, sess, authorA, "New Page", []string{"draft"}, buildDoc(para("block-1", "draft body")))
	opened := openEditor(t, env.svc, "fresh/page", authorA)
	if opened.PageID != sess.PageID || !opened.IsNew || opened.BaseRevision != 0 ||
		opened.DraftVersion != 2 || opened.Content != "draft body\n" || !slicesEqualStrings(opened.BlockIDs, []string{"block-1"}) ||
		len(opened.Tags) != 1 || opened.Tags[0] != "draft" {
		t.Fatalf("opened draft = %+v", opened)
	}
	if opened.LockToken == sess.LockToken {
		t.Fatal("token should rotate")
	}

	// StartNewPage again resumes existing draft and preserves its content.
	resumed, err := env.svc.StartNewPage("fresh/page", authorA, "Ignored Title")
	if err != nil {
		t.Fatalf("StartNewPage resume: %v", err)
	}
	if resumed.PageID != sess.PageID || resumed.DraftVersion != 2 || resumed.Content != "draft body\n" {
		t.Fatalf("resumed draft = %+v", resumed)
	}
	if resumed.Title != "New Page" {
		t.Fatalf("resumed title = %q, want existing draft title", resumed.Title)
	}

	// After lock expiry another author can take over the new-page draft.
	env.clock.Advance(ttl + time.Second)
	if _, ok := env.svc.LockStatusByPath("fresh/page"); ok {
		t.Fatal("expired lock still reported")
	}
	taken, err := env.svc.OpenEditor("fresh/page", authorB)
	if err != nil {
		t.Fatalf("OpenEditor takeover: %v", err)
	}
	if taken.PageID != sess.PageID || taken.IsNew != true || taken.BaseRevision != 0 {
		t.Fatalf("takeover session = %+v", taken)
	}

	// Validation: existing page, path conflicts, invalid path, long title.
	publishNew(t, env.svc, "existing/page", authorA, "Existing", nil, buildDoc(para("block-1", "x")))
	if _, err := env.svc.StartNewPage("existing/page", authorA, "Again"); !errors.Is(err, ErrPageExists) {
		t.Fatalf("StartNewPage existing error = %v", err)
	}
	if _, err := env.svc.StartNewPage("existing", authorA, "Prefix"); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("StartNewPage prefix conflict error = %v", err)
	}
	if _, err := env.svc.StartNewPage("existing/page/child", authorA, "Child"); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("StartNewPage extension conflict error = %v", err)
	}
	if _, err := env.svc.StartNewPage("Bad Path", authorA, "x"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("StartNewPage invalid path error = %v", err)
	}
	if _, err := env.svc.StartNewPage("search", authorA, "x"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("StartNewPage reserved path error = %v", err)
	}
	if _, err := env.svc.StartNewPage("valid-path", authorA, strings.Repeat("x", 201)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("StartNewPage long title error = %v", err)
	}
}

func TestLockHeartbeatRelease(t *testing.T) {
	env := newTestEnv(t)
	t0 := env.clock.Now()
	ttl := env.cfg.PageLockTTLDuration
	sess, err := env.svc.StartNewPage("heartbeat", authorA, "Heartbeat")
	if err != nil {
		t.Fatal(err)
	}

	exp, err := env.svc.Heartbeat(sess.PageID, sess.LockToken)
	if err != nil || !exp.Equal(t0.Add(ttl)) {
		t.Fatalf("Heartbeat = %v, %v", exp, err)
	}
	env.clock.Advance(5 * time.Minute)
	exp, err = env.svc.Heartbeat(sess.PageID, sess.LockToken)
	if err != nil || !exp.Equal(t0.Add(ttl)) {
		t.Fatalf("Heartbeat should not extend TTL: %v, %v", exp, err)
	}
	info, ok := env.svc.LockStatus(sess.PageID)
	if !ok || !info.ExpiresAt.Equal(t0.Add(ttl)) {
		t.Fatalf("LockStatus after heartbeat = %+v, %v", info, ok)
	}
	if _, err := env.svc.Heartbeat(sess.PageID, "wrong-token"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Heartbeat wrong token error = %v", err)
	}
	if err := env.svc.ReleaseLock(sess.PageID, "wrong-token"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("ReleaseLock wrong token error = %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); !ok {
		t.Fatal("wrong release removed the lock")
	}

	// Invalid author/token checks for SaveDraft.
	if _, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion, "x", nil, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("SaveDraft wrong author error = %v", err)
	}
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, "bad", sess.DraftVersion, "x", nil, ""); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("SaveDraft wrong token error = %v", err)
	}

	if err := env.svc.ReleaseLock(sess.PageID, sess.LockToken); err != nil {
		t.Fatalf("ReleaseLock: %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("lock still present after release")
	}
	if _, err := env.svc.Heartbeat(sess.PageID, sess.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("Heartbeat after release error = %v", err)
	}
	if err := env.svc.ReleaseLock(sess.PageID, sess.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("second ReleaseLock error = %v", err)
	}

	// Expired heartbeat removes the entry.
	sess2, err := env.svc.StartNewPage("heartbeat-two", authorA, "Two")
	if err != nil {
		t.Fatal(err)
	}
	env.clock.Advance(ttl + time.Second)
	if _, err := env.svc.Heartbeat(sess2.PageID, sess2.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("expired Heartbeat error = %v", err)
	}
	if _, ok := env.svc.LockStatus(sess2.PageID); ok {
		t.Fatal("expired heartbeat did not remove lock")
	}
}

func TestRestartInvalidatesLocks(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "restart/page", authorA, "Restart", nil, buildDoc(para("block-1", "body")))
	sess := openEditor(t, env.svc, "restart/page", authorA)
	if _, ok := env.svc.LockStatusByPath("restart/page"); !ok {
		t.Fatal("lock not active before restart")
	}
	svc := env.reopen()
	if _, ok := svc.LockStatusByPath("restart/page"); ok {
		t.Fatal("lock survived restart")
	}
	if _, err := svc.Heartbeat(sess.PageID, sess.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("old token after restart error = %v", err)
	}
	// Draft is still resumable by another author because it is persisted.
	other := openEditor(t, svc, "restart/page", authorB)
	if other.PageID != sess.PageID || other.BaseRevision != 1 {
		t.Fatalf("session after restart = %+v", other)
	}
}
