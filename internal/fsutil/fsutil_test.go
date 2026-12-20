package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizePagePath(t *testing.T) {
	good := map[string]string{
		"getting-started":   "getting-started",
		"topics/example":    "topics/example",
		"a_b/c-1/d2":        "a_b/c-1/d2",
		"2026/notes":        "2026/notes",
		"my-page-2":         "my-page-2",
		"legacy/diff":       "legacy/diff",
		"foo/diff":          "foo/diff",
		"contributions":     "contributions",
		"foo/contributions": "foo/contributions",
	}
	for in, want := range good {
		got, err := NormalizePagePath(in)
		if err != nil || got != want {
			t.Errorf("NormalizePagePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "/foo", "foo/", "foo//bar", "foo/./bar", "foo/../bar", "../etc/passwd",
		"Foo", "foo bar", "foo\\bar", "foo%2ebar", "foo\x00bar", "foo/-bar", "foo/bar-",
		"recent", "recent/foo", "api/x", "assets/x", "static/x", "og", "og/foo",
		"login", "logout", "index", "index/foo", "index/bar/baz", "create", "create/foo",
		"new", "new/foo", "mcp", "mcp/foo", "mcp/bar/baz",
		"on-this-day", "on-this-day/foo",
		"foo/edit", "foo/history", "foo/revisions", "foo/restore", "foo/edit/bar",
		"diff", "diff/foo", "foo/diff/bar", "foo/diff/1/2", "foo/create", "create/foo", "foo/create/bar",
		string(make([]byte, 65)),
		"a/" + strings.Repeat("b", 65),
		strings.Repeat("a/", 101) + "b",
	}
	for _, in := range bad {
		if got, err := NormalizePagePath(in); err == nil {
			t.Errorf("NormalizePagePath(%q) = %q, want error", in, got)
		}
	}
}

func TestIDValidators(t *testing.T) {
	if err := ValidatePageID("page-abcdef123456"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAuthorID("author-abcdef123456"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAssetID("asset-abcdef123456"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBlockID("block-abc_1"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"page-", "page-ABC", "page-short", "author-abcdef123456", "../page-abcdef"} {
		if ValidatePageID(bad) == nil {
			t.Errorf("ValidatePageID(%q) accepted", bad)
		}
	}
	if ValidateRevision(0) == nil || ValidateRevision(-1) == nil || ValidateRevision(1) != nil {
		t.Fatal("revision validation failed")
	}
	if !ValidRevisionDirName("000001") || ValidRevisionDirName("1") || ValidRevisionDirName("000001x") {
		t.Fatal("revision dir name validation failed")
	}
}

func TestSafeJoinAndSymlink(t *testing.T) {
	root := t.TempDir()
	got, err := SafeJoin(root, filepath.Join("pages", "foo"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, root) {
		t.Fatalf("safe join escaped root: %s", got)
	}
	for _, rel := range []string{"", ".", "..", "../x", "a/../../x", "/etc/passwd"} {
		if _, err := SafeJoin(root, rel); err == nil {
			t.Errorf("SafeJoin(%q) must fail", rel)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := SafeJoin(root, filepath.Join("link", "x")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}

func TestWriteFileAtomicAndJSON(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "file.json")
	if err := WriteJSONAtomic(p, map[string]any{"a": 1, "html": "<x>"}, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"html": "<x>"`) || !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("unexpected JSON encoding: %s", data)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "file.json" {
		t.Fatalf("temp file left behind: %v", entries)
	}
	var out map[string]any
	if err := ReadJSON(p, &out); err != nil {
		t.Fatal(err)
	}
	if out["a"].(float64) != 1 {
		t.Fatalf("unexpected decoded value: %v", out)
	}
	if err := os.WriteFile(p, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(p, &out); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestGenerateID(t *testing.T) {
	id, err := GenerateID("page", 6)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePageID(id); err != nil {
		t.Fatalf("generated id invalid: %v", err)
	}
	id2, _ := GenerateID("page", 6)
	if id == id2 {
		t.Fatal("ids should differ")
	}
}
