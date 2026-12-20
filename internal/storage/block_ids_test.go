package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
)

func TestDraftBlockIDsValidationAndLegacyLoad(t *testing.T) {
	dir := t.TempDir()
	s := mustNewDraftStore(t, dir)
	t0 := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)

	d := testDraft(pageID1, "some/page", "First\n\nSecond\n", t0)
	d.BlockIDs = []string{"block-1", "block-2"}
	if err := s.SaveDraft(d); err != nil {
		t.Fatalf("SaveDraft valid block_ids: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "drafts", pageID1+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"block_ids": [`) || !strings.Contains(string(raw), `"block-1"`) {
		t.Fatalf("draft JSON missing block_ids:\n%s", raw)
	}
	loaded, err := s.LoadDraft(pageID1)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if !reflect.DeepEqual(loaded.BlockIDs, []string{"block-1", "block-2"}) {
		t.Fatalf("loaded block_ids = %v", loaded.BlockIDs)
	}

	// Length, uniqueness and format validation on save.
	bad := []model.Draft{
		func() model.Draft { x := d; x.PageID = pageID2; x.BlockIDs = []string{"block-1"}; return x }(),
		func() model.Draft {
			x := d
			x.PageID = pageID2
			x.BlockIDs = []string{"block-1", "block-1"}
			return x
		}(),
		func() model.Draft {
			x := d
			x.PageID = pageID2
			x.BlockIDs = []string{"block-1", "not-a-block"}
			return x
		}(),
	}
	for i, candidate := range bad {
		if err := s.SaveDraft(candidate); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("SaveDraft invalid case %d error = %v, want ErrInvalidInput", i, err)
		}
	}

	// Legacy draft JSON without block_ids (markers in content) remains readable.
	legacy := map[string]any{
		"schema_version": model.SchemaVersion,
		"page_id":        pageID2,
		"path":           "some/page",
		"title":          "Legacy",
		"tags":           []string{},
		"base_revision":  1,
		"draft_version":  4,
		"content":        "<!-- block:block-old -->\nLegacy body\n",
		"updated_at":     t0,
		"updated_by":     author1,
		"is_new":         false,
	}
	legacyBytes, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "drafts", pageID2+".json"), legacyBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := s.LoadDraft(pageID2)
	if err != nil {
		t.Fatalf("LoadDraft legacy without block_ids: %v", err)
	}
	if gotLegacy.BlockIDs != nil || gotLegacy.Content != "<!-- block:block-old -->\nLegacy body\n" {
		t.Fatalf("legacy draft = %+v", gotLegacy)
	}

	// Corrupt on-disk block_ids are rejected on load.
	for i, ids := range [][]string{
		{"block-1"},
		{"block-1", "block-1"},
		{"block-1", "bad id"},
	} {
		corrupt := map[string]any{
			"schema_version": model.SchemaVersion,
			"page_id":        pageID3,
			"path":           "some/page",
			"title":          "Corrupt",
			"tags":           []string{},
			"base_revision":  1,
			"draft_version":  1,
			"content":        "First\n\nSecond\n",
			"block_ids":      ids,
			"updated_at":     t0,
			"updated_by":     author1,
			"is_new":         false,
		}
		data, _ := json.Marshal(corrupt)
		if err := os.WriteFile(filepath.Join(dir, "drafts", pageID3+".json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadDraft(pageID3); !errors.Is(err, ErrCorrupt) {
			t.Errorf("corrupt case %d error = %v, want ErrCorrupt", i, err)
		}
	}
}
