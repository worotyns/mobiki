package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDraftStorePrivatePermissions(t *testing.T) {
	dir := t.TempDir()
	s, err := NewDraftStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "drafts")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("drafts dir mode = %v err=%v, want 0700", fi, err)
	}
	d := testDraft(pageID1, "docs/private", "draft body", time.Now().UTC())
	if err := s.SaveDraft(d); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "drafts", pageID1+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("draft file mode = %v, want 0600", fi.Mode().Perm())
	}
}
