package wiki

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/storage"
)

func TestConcurrentAutosaveHeartbeatAndPublish(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "race/page", authorA, "Race", nil, buildDoc(para("block-1", "v1")))
	sess := openEditor(t, env.svc, "race/page", authorB)
	saved := saveDraft(t, env.svc, sess, authorB, "Race", nil, buildDoc(para("block-1", "v2 saved")))
	if saved.DraftVersion != 2 {
		t.Fatalf("version = %d", saved.DraftVersion)
	}
	baseExpiry := sess.LockExpiresAt

	// Concurrent heartbeats never extend or invalidate the lock.
	const heartbeatGoroutines = 12
	var hbWG sync.WaitGroup
	hbErrs := make(chan error, heartbeatGoroutines)
	for i := 0; i < heartbeatGoroutines; i++ {
		hbWG.Add(1)
		go func() {
			defer hbWG.Done()
			for j := 0; j < 25; j++ {
				exp, err := env.svc.Heartbeat(sess.PageID, sess.LockToken)
				if err != nil {
					hbErrs <- err
					return
				}
				if !exp.Equal(baseExpiry) {
					hbErrs <- errors.New("heartbeat returned changed expiry")
					return
				}
			}
		}()
	}
	hbWG.Wait()
	close(hbErrs)
	for err := range hbErrs {
		t.Fatalf("concurrent heartbeat: %v", err)
	}

	// Concurrent autosaves using the same base draft version: exactly one succeeds.
	const saveGoroutines = 8
	var saveWG sync.WaitGroup
	start := make(chan struct{})
	saveErrs := make(chan error, saveGoroutines)
	saveSuccess := 0
	var saveMu sync.Mutex
	for i := 0; i < saveGoroutines; i++ {
		i := i
		saveWG.Add(1)
		go func() {
			defer saveWG.Done()
			<-start
			_, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, saved.DraftVersion,
				"Race", nil, buildDoc(para("block-1", "concurrent body "+string(rune('a'+i)))))
			if err == nil {
				saveMu.Lock()
				saveSuccess++
				saveMu.Unlock()
				return
			}
			if !errors.Is(err, ErrDraftConflict) {
				saveErrs <- err
			}
		}()
	}
	close(start)
	saveWG.Wait()
	close(saveErrs)
	for err := range saveErrs {
		t.Fatalf("concurrent SaveDraft unexpected error: %v", err)
	}
	if saveSuccess != 1 {
		t.Fatalf("concurrent SaveDraft successes = %d, want 1", saveSuccess)
	}
	latest, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.DraftVersion != 3 {
		t.Fatalf("draft version after concurrent saves = %d, want 3", latest.DraftVersion)
	}

	// Concurrent publishes with the current draft: exactly one succeeds, while
	// readers concurrently query indexes.
	stopReaders := make(chan struct{})
	readerErrs := make(chan error, 16)
	var readerWG sync.WaitGroup
	for r := 0; r < 4; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				if _, err := env.svc.GetPage("race/page"); err != nil {
					readerErrs <- err
					return
				}
				_ = env.svc.Search("race", 10)
				_ = env.svc.AllPages()
				_ = env.svc.RandomPage()
				_ = env.svc.Backlinks("race/page")
				_ = env.svc.Recent(10)
			}
		}()
	}

	const publishGoroutines = 8
	var pubWG sync.WaitGroup
	pubStart := make(chan struct{})
	pubErrs := make(chan error, publishGoroutines)
	pubSuccess := 0
	var pubMu sync.Mutex
	for i := 0; i < publishGoroutines; i++ {
		pubWG.Add(1)
		go func() {
			defer pubWG.Done()
			<-pubStart
			_, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, latest.DraftVersion,
				latest.Title, latest.Tags, latest.Content)
			if err == nil {
				pubMu.Lock()
				pubSuccess++
				pubMu.Unlock()
				return
			}
			if !errors.Is(err, ErrLockExpired) && !errors.Is(err, ErrInvalidToken) && !errors.Is(err, ErrDraftConflict) {
				pubErrs <- err
			}
		}()
	}
	close(pubStart)
	pubWG.Wait()
	close(pubErrs)
	close(stopReaders)
	readerWG.Wait()
	close(readerErrs)
	for err := range pubErrs {
		t.Fatalf("concurrent Publish unexpected error: %v", err)
	}
	for err := range readerErrs {
		t.Fatalf("concurrent reader error: %v", err)
	}
	if pubSuccess != 1 {
		t.Fatalf("concurrent Publish successes = %d, want 1", pubSuccess)
	}

	current, err := env.pages.LoadCurrent("race/page")
	if err != nil {
		t.Fatal(err)
	}
	if current.Revision != 2 || current.Content != latest.Content {
		t.Fatalf("final page = %+v", current)
	}
	if _, err := env.drafts.LoadDraft(sess.PageID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("draft after concurrent publish: %v", err)
	}
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("lock still present after concurrent publish")
	}
	if _, err := env.svc.Heartbeat(sess.PageID, sess.LockToken); !errors.Is(err, ErrLockExpired) {
		t.Fatalf("heartbeat after publish: %v", err)
	}
	view, err := env.svc.GetPage("race/page")
	if err != nil || view.Record.Revision != 2 {
		t.Fatalf("final GetPage = %+v, %v", view, err)
	}
	if hits := env.svc.Search("concurrent body", 10); len(hits) != 1 || hits[0].Path != "race/page" {
		t.Fatalf("final search = %+v", hits)
	}
}

func TestConcurrentOpenEditorAndStartNewPage(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "race/open", authorA, "Open", nil, buildDoc(para("block-1", "v1")))

	type result struct {
		author  string
		session *EditorSession
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, author := range []string{authorA, authorB} {
		author := author
		go func() {
			<-start
			sess, err := env.svc.OpenEditor("race/open", author)
			results <- result{author: author, session: sess, err: err}
		}()
	}
	close(start)
	var winner *EditorSession
	var lockedCount int
	for i := 0; i < 2; i++ {
		res := <-results
		if res.err == nil {
			if winner != nil {
				t.Fatal("two concurrent OpenEditor calls both succeeded")
			}
			winner = res.session
		} else if errors.Is(res.err, ErrLocked) {
			lockedCount++
		} else {
			t.Fatalf("unexpected OpenEditor error: %v", res.err)
		}
	}
	if winner == nil || lockedCount != 1 {
		t.Fatalf("winner=%+v lockedCount=%d", winner, lockedCount)
	}
	info, ok := env.svc.LockStatus(winner.PageID)
	if !ok || info.AuthorID == "" {
		t.Fatalf("lock after concurrent open = %+v, %v", info, ok)
	}
	if err := env.svc.ReleaseLock(winner.PageID, winner.LockToken); err != nil {
		t.Fatal(err)
	}

	// Concurrent explicit creation of the same new page draft.
	start2 := make(chan struct{})
	results2 := make(chan result, 2)
	for _, author := range []string{authorA, authorB} {
		author := author
		go func() {
			<-start2
			sess, err := env.svc.StartNewPage("race/fresh", author, "New")
			results2 <- result{author: author, session: sess, err: err}
		}()
	}
	close(start2)
	var newWinner *EditorSession
	var newLocked int
	for i := 0; i < 2; i++ {
		res := <-results2
		if res.err == nil {
			if newWinner != nil {
				t.Fatal("two concurrent StartNewPage calls both succeeded")
			}
			newWinner = res.session
		} else if errors.Is(res.err, ErrLocked) {
			newLocked++
		} else {
			t.Fatalf("unexpected StartNewPage error: %v", res.err)
		}
	}
	if newWinner == nil || newLocked != 1 || !newWinner.IsNew {
		t.Fatalf("newWinner=%+v newLocked=%d", newWinner, newLocked)
	}
	drafts, err := env.drafts.FindDraftsByPath("race/fresh")
	if err != nil || len(drafts) != 1 {
		t.Fatalf("expected exactly one new-page draft, got %+v, %v", drafts, err)
	}
}

func TestClockInjectionLockBoundary(t *testing.T) {
	env := newTestEnv(t)
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	env.clock.Set(t0)
	sess, err := env.svc.StartNewPage("boundary", authorA, "Boundary")
	if err != nil {
		t.Fatal(err)
	}
	ttl := env.cfg.PageLockTTLDuration
	// Right before expiry the lock is still valid.
	env.clock.Set(t0.Add(ttl - time.Nanosecond))
	if _, ok := env.svc.LockStatus(sess.PageID); !ok {
		t.Fatal("lock should be valid just before expiry")
	}
	// At the exact expiry instant the lock is expired.
	env.clock.Set(t0.Add(ttl))
	if _, ok := env.svc.LockStatus(sess.PageID); ok {
		t.Fatal("lock should be expired at exact TTL boundary")
	}
}
