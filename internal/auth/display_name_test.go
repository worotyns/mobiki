package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func mustCreateAuthor(t *testing.T, svc *Service, id, displayName string) *Author {
	t.Helper()
	author := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      id,
		DisplayName:   displayName,
		CreatedAt:     svc.now(),
		Credentials:   []webauthn.Credential{testCredential(1)},
	}
	if err := svc.createAuthor(author); err != nil {
		t.Fatalf("createAuthor(%q, %q): %v", id, displayName, err)
	}
	return author
}

func TestVisibleDisplayName(t *testing.T) {
	now := testTime()
	retired := now.Add(-time.Hour)

	cases := []struct {
		name   string
		author *Author
		now    time.Time
		want   string
	}{
		{
			name:   "nil",
			author: nil,
			now:    now,
			want:   "",
		},
		{
			name:   "empty_history",
			author: &Author{DisplayName: "Bolec"},
			now:    now,
			want:   "Bolec",
		},
		{
			name: "single_change_active",
			author: &Author{
				DisplayName:        "Bolec",
				DisplayNameHistory: []DisplayNameChange{{Name: "Mateusz Worotyński", RetiredAt: retired}},
			},
			now:  now,
			want: "Bolec (Mateusz Worotyński)",
		},
		{
			name: "single_change_just_before_boundary",
			author: &Author{
				DisplayName:        "Bolec",
				DisplayNameHistory: []DisplayNameChange{{Name: "Mateusz Worotyński", RetiredAt: retired}},
			},
			now:  retired.Add(DisplayNameRetention - time.Nanosecond),
			want: "Bolec (Mateusz Worotyński)",
		},
		{
			name: "single_change_at_boundary_hidden",
			author: &Author{
				DisplayName:        "Bolec",
				DisplayNameHistory: []DisplayNameChange{{Name: "Mateusz Worotyński", RetiredAt: retired}},
			},
			now:  retired.Add(DisplayNameRetention),
			want: "Bolec",
		},
		{
			name: "single_change_after_boundary_hidden",
			author: &Author{
				DisplayName:        "Bolec",
				DisplayNameHistory: []DisplayNameChange{{Name: "Mateusz Worotyński", RetiredAt: retired}},
			},
			now:  retired.Add(DisplayNameRetention + time.Second),
			want: "Bolec",
		},
		{
			name: "multiple_newest_first_and_expired_filtered",
			author: &Author{
				DisplayName: "Zofia Kot #2",
				DisplayNameHistory: []DisplayNameChange{
					{Name: "Anna Nowak", RetiredAt: now.Add(-40 * 24 * time.Hour)},
					{Name: "Ewa Lis", RetiredAt: now.Add(-10 * 24 * time.Hour)},
					{Name: "Żółć Ćma", RetiredAt: now.Add(-2 * 24 * time.Hour)},
				},
			},
			now:  now,
			want: "Zofia Kot #2 (Żółć Ćma) (Ewa Lis)",
		},
		{
			name: "unsorted_input_still_newest_first",
			author: &Author{
				DisplayName: "Anna Maria Nowak",
				DisplayNameHistory: []DisplayNameChange{
					{Name: "Stare Imię", RetiredAt: now.Add(-20 * 24 * time.Hour)},
					{Name: "Nowsze Imię", RetiredAt: now.Add(-5 * 24 * time.Hour)},
				},
			},
			now:  now,
			want: "Anna Maria Nowak (Nowsze Imię) (Stare Imię)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VisibleDisplayName(tc.author, tc.now); got != tc.want {
				t.Fatalf("VisibleDisplayName = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChangeDisplayNameValidationAndNoop(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	mustCreateAuthor(t, svc, testAuthorID, "Mateusz Worotyński")

	for _, bad := range []string{
		"",
		"   ",
		"Bolec",
		"Jan 123",
		"Jan #2",
		"Jan_Kowalski",
		"line\nbreak name",
		"a\tb",
	} {
		if _, err := svc.ChangeDisplayName(testAuthorID, bad); !errors.Is(err, ErrInvalidDisplayName) {
			t.Errorf("ChangeDisplayName(%q) error = %v, want ErrInvalidDisplayName", bad, err)
		}
	}
	if _, err := svc.ChangeDisplayName("author-ffffffffffff", "Jan Kowalski"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing author error = %v, want ErrNotFound", err)
	}
	if _, err := svc.ChangeDisplayName("bad", "Jan Kowalski"); !errors.Is(err, ErrInvalidAuthorID) {
		t.Fatalf("invalid author error = %v, want ErrInvalidAuthorID", err)
	}
	for _, same := range []string{
		"Mateusz Worotyński",
		"  mateusz   worotyński  ",
		"MATEUSZ WOROTYŃSKI",
	} {
		if _, err := svc.ChangeDisplayName(testAuthorID, same); !errors.Is(err, ErrDisplayNameUnchanged) {
			t.Fatalf("ChangeDisplayName(%q) error = %v, want ErrDisplayNameUnchanged", same, err)
		}
	}
	got, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Mateusz Worotyński" || len(got.DisplayNameHistory) != 0 {
		t.Fatalf("failed changes mutated author: %+v", got)
	}
	raw, err := os.ReadFile(filepath.Join(svc.authorsDir, testAuthorID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["display_name_history"]; ok {
		t.Fatal("unchanged/invalid changes must not write display_name_history")
	}
}

func TestChangeDisplayNameHistoryPersistenceBoundaryAndCleanup(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	mustCreateAuthor(t, svc, testAuthorID, "Mateusz Worotyński")

	clock.Advance(time.Hour)
	first := clock.Now()
	updated, err := svc.ChangeDisplayName(testAuthorID, "Bolec Testowy")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Bolec Testowy" || len(updated.DisplayNameHistory) != 1 {
		t.Fatalf("first change = %+v", updated)
	}
	if h := updated.DisplayNameHistory[0]; h.Name != "Mateusz Worotyński" || !h.RetiredAt.Equal(first) {
		t.Fatalf("first history entry = %+v", h)
	}
	if got := VisibleDisplayName(updated, clock.Now()); got != "Bolec Testowy (Mateusz Worotyński)" {
		t.Fatalf("visible after first change = %q", got)
	}

	// Persisted and reloaded with history.
	reloaded, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DisplayName != "Bolec Testowy" || len(reloaded.DisplayNameHistory) != 1 ||
		reloaded.DisplayNameHistory[0].Name != "Mateusz Worotyński" {
		t.Fatalf("reloaded author = %+v", reloaded)
	}

	clock.Advance(10 * 24 * time.Hour)
	second := clock.Now()
	updated, err = svc.ChangeDisplayName(testAuthorID, "Anna Maria Nowak")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Anna Maria Nowak" || len(updated.DisplayNameHistory) != 2 {
		t.Fatalf("second change = %+v", updated)
	}
	if updated.DisplayNameHistory[0].Name != "Bolec Testowy" || !updated.DisplayNameHistory[0].RetiredAt.Equal(second) ||
		updated.DisplayNameHistory[1].Name != "Mateusz Worotyński" || !updated.DisplayNameHistory[1].RetiredAt.Equal(first) {
		t.Fatalf("second history = %+v", updated.DisplayNameHistory)
	}
	if got := VisibleDisplayName(updated, clock.Now()); got != "Anna Maria Nowak (Bolec Testowy) (Mateusz Worotyński)" {
		t.Fatalf("visible with two entries = %q", got)
	}

	// At exactly first retired_at + 30d the oldest name disappears, newer stays.
	atFirstBoundary := first.Add(DisplayNameRetention)
	if got := VisibleDisplayName(updated, atFirstBoundary); got != "Anna Maria Nowak (Bolec Testowy)" {
		t.Fatalf("visible at first boundary = %q", got)
	}
	// Just before boundary it is still visible.
	if got := VisibleDisplayName(updated, atFirstBoundary.Add(-time.Nanosecond)); got != "Anna Maria Nowak (Bolec Testowy) (Mateusz Worotyński)" {
		t.Fatalf("visible before first boundary = %q", got)
	}
	// At second retired_at + 30d everything old is gone.
	if got := VisibleDisplayName(updated, second.Add(DisplayNameRetention)); got != "Anna Maria Nowak" {
		t.Fatalf("visible at second boundary = %q", got)
	}

	// Lazy cleanup on the next write drops expired entries from disk.
	clock.Set(second.Add(DisplayNameRetention + time.Second))
	updated, err = svc.ChangeDisplayName(testAuthorID, "Ewa Lis")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Ewa Lis" || len(updated.DisplayNameHistory) != 1 ||
		updated.DisplayNameHistory[0].Name != "Anna Maria Nowak" {
		t.Fatalf("cleanup history = %+v", updated.DisplayNameHistory)
	}
	if got := VisibleDisplayName(updated, clock.Now()); got != "Ewa Lis (Anna Maria Nowak)" {
		t.Fatalf("visible after cleanup change = %q", got)
	}
	// A plain read never mutates the file (cleanup only happens on write).
	before, err := os.ReadFile(filepath.Join(svc.authorsDir, testAuthorID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetAuthor(testAuthorID); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(svc.authorsDir, testAuthorID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("GetAuthor mutated the author file")
	}
}

func TestChangeDisplayNameReturningToOwnNameAndOwnHistory(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	mustCreateAuthor(t, svc, testAuthorID, "Jan Kowalski")
	mustCreateAuthor(t, svc, testAuthorID2, "Anna Nowak")

	// Other author owns Jan Kowalski, so Anna's change gets #2.
	updated, err := svc.ChangeDisplayName(testAuthorID2, "Jan Kowalski")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Jan Kowalski #2" {
		t.Fatalf("colliding rename = %q, want Jan Kowalski #2", updated.DisplayName)
	}
	if got := VisibleDisplayName(updated, clock.Now()); got != "Jan Kowalski #2 (Anna Nowak)" {
		t.Fatalf("visible after collision = %q", got)
	}

	// Returning to her own active historical name must not get a suffix and
	// must not leave a duplicate "(Anna Nowak)" entry.
	clock.Advance(time.Hour)
	updated, err = svc.ChangeDisplayName(testAuthorID2, "Anna Nowak")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Anna Nowak" || len(updated.DisplayNameHistory) != 1 {
		t.Fatalf("return-to-own name = %+v", updated)
	}
	if updated.DisplayNameHistory[0].Name != "Jan Kowalski #2" {
		t.Fatalf("return history = %+v", updated.DisplayNameHistory)
	}
	got := VisibleDisplayName(updated, clock.Now())
	if got != "Anna Nowak (Jan Kowalski #2)" {
		t.Fatalf("visible after return = %q", got)
	}
	if got == "Anna Nowak (Jan Kowalski #2) (Anna Nowak)" {
		t.Fatal("duplicate parentheses from own historical name")
	}

	// Changing away again keeps the returned name only once in history.
	clock.Advance(time.Hour)
	updated, err = svc.ChangeDisplayName(testAuthorID2, "Ewa Lis")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.DisplayNameHistory) != 2 ||
		updated.DisplayNameHistory[0].Name != "Anna Nowak" ||
		updated.DisplayNameHistory[1].Name != "Jan Kowalski #2" {
		t.Fatalf("history after leaving returned name = %+v", updated.DisplayNameHistory)
	}
	if got := VisibleDisplayName(updated, clock.Now()); got != "Ewa Lis (Anna Nowak) (Jan Kowalski #2)" {
		t.Fatalf("visible after leaving returned name = %q", got)
	}
}

func TestChangeDisplayNameCollisionsWithActiveOtherHistoryAndExpiry(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	mustCreateAuthor(t, svc, testAuthorID, "Piotr Zieliński")
	mustCreateAuthor(t, svc, testAuthorID2, "Marek Nowak")
	const id3 = "author-abcdef111111"
	const id4 = "author-abcdef222222"
	const id5 = "author-abcdef333333"
	mustCreateAuthor(t, svc, id3, "Karol Krawczyk")
	mustCreateAuthor(t, svc, id4, "Ola Dąbrowska")
	mustCreateAuthor(t, svc, id5, "Tomek Lis")

	// Piotr retires his name; it remains active for 30 days.
	start := clock.Now()
	if _, err := svc.ChangeDisplayName(testAuthorID, "Ewa Lis"); err != nil {
		t.Fatal(err)
	}
	// Collides with another author's active historical name -> #2.
	clock.Advance(time.Hour)
	b, err := svc.ChangeDisplayName(testAuthorID2, "Piotr Zieliński")
	if err != nil {
		t.Fatal(err)
	}
	if b.DisplayName != "Piotr Zieliński #2" {
		t.Fatalf("collision with active history = %q, want #2", b.DisplayName)
	}
	// Existing suffixed name is taken too -> #3.
	clock.Advance(time.Hour)
	c, err := svc.ChangeDisplayName(id3, "Piotr Zieliński")
	if err != nil {
		t.Fatal(err)
	}
	if c.DisplayName != "Piotr Zieliński #3" {
		t.Fatalf("next collision = %q, want #3", c.DisplayName)
	}

	// Just before the 30-day boundary the retired name is still taken -> #4.
	clock.Set(start.Add(DisplayNameRetention - time.Nanosecond))
	d, err := svc.ChangeDisplayName(id4, "Piotr Zieliński")
	if err != nil {
		t.Fatal(err)
	}
	if d.DisplayName != "Piotr Zieliński #4" {
		t.Fatalf("collision just before expiry = %q, want #4", d.DisplayName)
	}

	// At the exact boundary the old retired name is no longer public and no
	// longer blocks; the unsuffixed base becomes available again.
	clock.Set(start.Add(DisplayNameRetention))
	e, err := svc.ChangeDisplayName(id5, "Piotr Zieliński")
	if err != nil {
		t.Fatal(err)
	}
	if e.DisplayName != "Piotr Zieliński" {
		t.Fatalf("name after expiry = %q, want unsuffixed", e.DisplayName)
	}
}

func TestRegistrationUniquenessConsidersActiveOtherHistory(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	mustCreateAuthor(t, svc, testAuthorID, "Piotr Zieliński")
	if _, err := svc.ChangeDisplayName(testAuthorID, "Ewa Lis"); err != nil {
		t.Fatal(err)
	}
	newcomer := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      testAuthorID2,
		CreatedAt:     clock.Now(),
		Credentials:   []webauthn.Credential{},
	}
	if err := svc.createAuthorWithUniqueDisplayName(newcomer, "Piotr Zieliński"); err != nil {
		t.Fatal(err)
	}
	if newcomer.DisplayName != "Piotr Zieliński #2" {
		t.Fatalf("registration during active history = %q, want #2", newcomer.DisplayName)
	}

	clock.Advance(DisplayNameRetention)
	const id3 = "author-abcdef111111"
	newcomer2 := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      id3,
		CreatedAt:     clock.Now(),
		Credentials:   []webauthn.Credential{},
	}
	if err := svc.createAuthorWithUniqueDisplayName(newcomer2, "Piotr Zieliński"); err != nil {
		t.Fatal(err)
	}
	if newcomer2.DisplayName != "Piotr Zieliński" {
		t.Fatalf("registration after history expiry = %q, want base", newcomer2.DisplayName)
	}
}

func TestChangeDisplayNameConcurrentWithRegistrations(t *testing.T) {
	svc := newTestService(t, nil)
	const changers = 12
	const registrations = 8
	const total = changers + registrations
	ids := make([]string, changers)
	for i := 0; i < changers; i++ {
		ids[i] = fmt.Sprintf("author-%012x", i+1)
		mustCreateAuthor(t, svc, ids[i], fmt.Sprintf("Autor %c", 'A'+i))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, total)
	start := make(chan struct{})
	for i := 0; i < changers; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			if _, err := svc.ChangeDisplayName(id, "Wspólne Imię"); err != nil {
				errCh <- err
			}
		}(ids[i])
	}
	for i := 0; i < registrations; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			author := &Author{
				SchemaVersion: AuthorSchemaVersion,
				AuthorID:      fmt.Sprintf("author-%012x", 100+i),
				CreatedAt:     testTime(),
				Credentials:   []webauthn.Credential{},
			}
			if err := svc.createAuthorWithUniqueDisplayName(author, "Wspólne Imię"); err != nil {
				errCh <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent change/registration: %v", err)
	}

	list, err := svc.ListAuthors()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != total {
		t.Fatalf("authors = %d, want %d", len(list), total)
	}
	got := make(map[string]bool, total)
	for _, author := range list {
		if got[author.DisplayName] {
			t.Fatalf("duplicate current display name %q", author.DisplayName)
		}
		got[author.DisplayName] = true
	}
	for i := 1; i <= total; i++ {
		want := "Wspólne Imię"
		if i > 1 {
			want = fmt.Sprintf("Wspólne Imię #%d", i)
		}
		if !got[want] {
			t.Errorf("missing assigned current name %q", want)
		}
	}
	// Every changed author gained exactly one history entry with their old name.
	for i := 0; i < changers; i++ {
		author, err := svc.GetAuthor(ids[i])
		if err != nil {
			t.Fatal(err)
		}
		if len(author.DisplayNameHistory) != 1 || author.DisplayNameHistory[0].Name != fmt.Sprintf("Autor %c", 'A'+i) {
			t.Fatalf("changed author %s history = %+v", ids[i], author.DisplayNameHistory)
		}
	}
}

func TestAuthorHistoryCorruptValidation(t *testing.T) {
	svc := newTestService(t, nil)
	for _, tc := range []struct {
		name    string
		history []DisplayNameChange
	}{
		{"invalid_name", []DisplayNameChange{{Name: "bad\nname", RetiredAt: testTime()}}},
		{"empty_name", []DisplayNameChange{{Name: "   ", RetiredAt: testTime()}}},
		{"missing_retired_at", []DisplayNameChange{{Name: "Alice Smith"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeAuthorFixture(t, svc, &Author{
				SchemaVersion:      AuthorSchemaVersion,
				AuthorID:           testAuthorID,
				DisplayName:        "Alice Smith",
				CreatedAt:          testTime(),
				Credentials:        []webauthn.Credential{},
				DisplayNameHistory: tc.history,
			})
			defer os.Remove(filepath.Join(svc.authorsDir, testAuthorID+".json"))
			if _, err := svc.GetAuthor(testAuthorID); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("GetAuthor error = %v, want ErrCorrupt", err)
			}
		})
	}
}
