package wiki

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func publishOnThisDayRevision(t *testing.T, env *testEnv, at time.Time, path, author, title string, tags []string, content string) *PublishResult {
	t.Helper()
	env.clock.Set(at)
	sess := openEditor(t, env.svc, path, author)
	saveDraft(t, env.svc, sess, author, title, tags, content)
	return publishDraft(t, env.svc, sess, author, sess.BaseRevision)
}

func TestOnThisDayMatchesOtherYearsAndSorts(t *testing.T) {
	env := newTestEnv(t)

	alphaAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
	betaAt := time.Date(2025, 6, 15, 9, 0, 0, 0, time.UTC)
	gammaAt := time.Date(2023, 6, 15, 12, 0, 0, 0, time.UTC)
	deltaAt := time.Date(2025, 6, 15, 8, 0, 0, 0, time.UTC)

	env.clock.Set(alphaAt)
	publishNew(t, env.svc, "alpha", authorA, "Alpha", []string{"first"}, buildDoc(para("block-a1", "Alpha body")))
	env.clock.Set(betaAt)
	publishNew(t, env.svc, "beta", authorB, "Beta", []string{"second"}, buildDoc(para("block-b1", "Beta body")))
	env.clock.Set(gammaAt)
	publishNew(t, env.svc, "gamma", authorC, "gamma", nil, buildDoc(para("block-g1", "Gamma body")))
	env.clock.Set(deltaAt)
	publishNew(t, env.svc, "delta", authorA, "Delta", nil, buildDoc(para("block-d1", "Delta body")))

	// Same day but the current year must be excluded.
	env.clock.Set(time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "current-year", authorA, "Current", nil, buildDoc(para("block-c1", "Current body")))
	// Different day and different month must be excluded.
	env.clock.Set(time.Date(2025, 6, 14, 8, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "other-day", authorA, "Other Day", nil, buildDoc(para("block-o1", "Other day body")))
	env.clock.Set(time.Date(2025, 7, 15, 8, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "other-month", authorA, "Other Month", nil, buildDoc(para("block-m1", "Other month body")))

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	entries, err := env.svc.OnThisDay(now)
	if err != nil {
		t.Fatalf("OnThisDay: %v", err)
	}
	if len(entries) != 4 {
		t.Fatalf("OnThisDay returned %d entries, want 4: %+v", len(entries), entries)
	}
	want := []struct {
		path string
		year int
	}{
		{"beta", 2025},
		{"delta", 2025},
		{"alpha", 2024},
		{"gamma", 2023},
	}
	for i, w := range want {
		if entries[i].Path != w.path || entries[i].Year != w.year {
			t.Errorf("entry %d = path %q year %d, want path %q year %d", i, entries[i].Path, entries[i].Year, w.path, w.year)
		}
	}
	beta := entries[0]
	if beta.PageID == "" || beta.Title != "Beta" || beta.Revision != 1 || !beta.UpdatedAt.Equal(betaAt) || beta.UpdatedBy != authorB {
		t.Errorf("beta entry fields = %+v", beta)
	}
	if len(beta.Tags) != 1 || beta.Tags[0] != "second" {
		t.Errorf("beta tags = %v, want [second]", beta.Tags)
	}
}

func TestOnThisDayDedupesToNewestRevisionPerDayAndKeepsYearsSeparate(t *testing.T) {
	env := newTestEnv(t)
	content := func(id, text string) string { return buildDoc(para(id, text)) }

	env.clock.Set(time.Date(2024, 6, 15, 8, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "story", authorA, "Old title", []string{"old"}, content("block-h1", "2024 body"))

	env.clock.Set(time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC))
	publishOnThisDayRevision(t, env, env.clock.Now(), "story", authorA, "Morning", []string{"morning"}, content("block-h1", "2025 morning body"))

	eveningAt := time.Date(2025, 6, 15, 18, 0, 0, 0, time.UTC)
	env.clock.Set(eveningAt)
	publishOnThisDayRevision(t, env, eveningAt, "story", authorB, "Evening", []string{"evening"}, content("block-h1", "2025 evening body"))

	// Same timestamp as the previous revision: the higher revision number wins.
	env.clock.Set(eveningAt)
	publishOnThisDayRevision(t, env, eveningAt, "story", authorC, "Evening final", []string{"final"}, content("block-h1", "2025 final body"))

	// Next day is not part of the 15 June grouping.
	publishOnThisDayRevision(t, env, time.Date(2025, 6, 16, 9, 0, 0, 0, time.UTC), "story", authorA, "Next day", nil, content("block-h1", "next day body"))

	entries, err := env.svc.OnThisDay(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("OnThisDay: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("OnThisDay returned %d entries, want 2 (2025 and 2024): %+v", len(entries), entries)
	}
	latest := entries[0]
	if latest.Year != 2025 || latest.Revision != 4 || latest.Title != "Evening final" ||
		latest.UpdatedBy != authorC || !latest.UpdatedAt.Equal(eveningAt) {
		t.Errorf("2025 entry = %+v, want revision 4 Evening final by %s", latest, authorC)
	}
	if len(latest.Tags) != 1 || latest.Tags[0] != "final" {
		t.Errorf("2025 tags = %v, want [final]", latest.Tags)
	}
	old := entries[1]
	if old.Year != 2024 || old.Revision != 1 || old.Title != "Old title" || old.UpdatedBy != authorA {
		t.Errorf("2024 entry = %+v, want revision 1 Old title by %s", old, authorA)
	}
	if len(old.Tags) != 1 || old.Tags[0] != "old" {
		t.Errorf("2024 tags = %v, want [old]", old.Tags)
	}
}

func TestOnThisDayTimezoneUsesNowLocation(t *testing.T) {
	env := newTestEnv(t)
	// Published at 23:30 UTC on 28 February: 1 March 00:30 in UTC+1, still
	// 28 February in UTC and in UTC-5.
	env.clock.Set(time.Date(2025, 2, 28, 23, 30, 0, 0, time.UTC))
	publishNew(t, env.svc, "timezone", authorA, "Time Zone", nil, buildDoc(para("block-t1", "Timezone body")))

	plusOne := time.FixedZone("UTC+1", 3600)
	entries, err := env.svc.OnThisDay(time.Date(2026, 3, 1, 12, 0, 0, 0, plusOne))
	if err != nil {
		t.Fatalf("OnThisDay UTC+1: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "timezone" || entries[0].Year != 2025 {
		t.Fatalf("OnThisDay UTC+1 = %+v, want timezone in 2025", entries)
	}

	entries, err = env.svc.OnThisDay(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("OnThisDay UTC: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("OnThisDay UTC = %+v, want empty (revision is still 28 February UTC)", entries)
	}

	minusFive := time.FixedZone("UTC-5", -5*3600)
	entries, err = env.svc.OnThisDay(time.Date(2026, 2, 28, 12, 0, 0, 0, minusFive))
	if err != nil {
		t.Fatalf("OnThisDay UTC-5: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "timezone" || entries[0].Year != 2025 {
		t.Fatalf("OnThisDay UTC-5 = %+v, want timezone in 2025", entries)
	}
}

func TestOnThisDayIgnoresDraftsAndReturnsEmptyList(t *testing.T) {
	env := newTestEnv(t)
	env.clock.Set(time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC))
	sess, err := env.svc.StartNewPage("draft-only", authorA, "Draft Only")
	if err != nil {
		t.Fatalf("StartNewPage: %v", err)
	}
	if _, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion, "Draft Only", nil, buildDoc(para("block-dr1", "Unpublished"))); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	entries, err := env.svc.OnThisDay(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("OnThisDay: %v", err)
	}
	if entries == nil {
		t.Fatal("OnThisDay returned nil slice, want empty non-nil slice")
	}
	if len(entries) != 0 {
		t.Fatalf("OnThisDay included draft-only page: %+v", entries)
	}
}

func TestOnThisDaySkipsCorruptPageAndLogs(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	env := newTestEnv(t, WithLogger(logger))

	env.clock.Set(time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "good", authorA, "Good Page", nil, buildDoc(para("block-g1", "Good body")))
	env.clock.Set(time.Date(2025, 6, 15, 13, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "broken", authorB, "Broken Page", nil, buildDoc(para("block-b1", "Broken body")))

	metaPath := filepath.Join(env.dir, "pages", "broken", "revisions", "000001", "page.json")
	if err := os.WriteFile(metaPath, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("corrupt page metadata: %v", err)
	}

	entries, err := env.svc.OnThisDay(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("OnThisDay: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "good" {
		t.Fatalf("OnThisDay = %+v, want only good page", entries)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "on this day skipped corrupt page") || !strings.Contains(logs, "broken") {
		t.Errorf("expected corrupt page warning in logs, got %q", logs)
	}
}

func TestOnThisDayIgnoresZeroTimestamps(t *testing.T) {
	env := newTestEnv(t)
	env.clock.Set(time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC))
	publishNew(t, env.svc, "zero-time", authorA, "Zero Time", nil, buildDoc(para("block-z1", "Zero body")))

	metaPath := filepath.Join(env.dir, "pages", "zero-time", "revisions", "000001", "page.json")
	data, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read page.json: %v", err)
	}
	corrupt := strings.Replace(string(data), `"updated_at": "2025-01-01T12:00:00Z"`, `"updated_at": "0001-01-01T00:00:00Z"`, 1)
	if corrupt == string(data) {
		t.Fatalf("updated_at pattern not found in %s", data)
	}
	if err := os.WriteFile(metaPath, []byte(corrupt), 0o644); err != nil {
		t.Fatalf("write page.json: %v", err)
	}

	entries, err := env.svc.OnThisDay(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("OnThisDay: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("OnThisDay included zero timestamp: %+v", entries)
	}
}
