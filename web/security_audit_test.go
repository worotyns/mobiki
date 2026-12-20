package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeNextOpenRedirectHardening(t *testing.T) {
	allowed := []string{"/", "/create", "/docs/hello/edit", "/search?q=test"}
	for _, in := range allowed {
		if got := safeNext(in); got != in && in != "" {
			t.Errorf("safeNext(%q) = %q, want unchanged", in, got)
		}
	}
	rejected := []string{
		"//evil.example", "https://evil.example", "javascript:alert(1)",
		"/\\evil.example", "/%5cevil.example", "/%2f%2fevil.example",
		"/%09//evil.example", "/foo%00bar", "/foo bar", "/%0d%0aLocation:%20x",
		"////evil.example", "/%252f%252fevil.example",
	}
	for _, in := range rejected {
		if got := safeNext(in); got != "/" {
			t.Errorf("safeNext(%q) = %q, want /", in, got)
		}
	}
}

func TestDynamicResponsesUseNoStoreAndAssetsAreSandboxed(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")
	env.publishPage("docs/page", "author-aaaaaa", "Page", nil, "<!-- block:block-b1 -->\nBody\n")

	for _, tc := range []struct {
		name   string
		target string
		cookie bool
	}{
		{"home", "/", false},
		{"page", "/docs/page", false},
		{"login", "/login", false},
		{"editor", "/docs/page/edit", true},
		{"profile", "/author/author-aaaaaa", true},
	} {
		var cookies []*http.Cookie
		if tc.cookie {
			cookies = []*http.Cookie{cookie}
		}
		rec := env.get(tc.target, cookies...)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", tc.name, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q, want no-store", tc.name, got)
		}
	}
	rec := env.postJSON(sess, cookie, "/api/heartbeat", map[string]any{"page_id": "page-x", "token": "bad"})
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("API Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}

	rec = env.uploadAsset(sess, cookie, "pixel.png", tinyPNG(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d body=%s", rec.Code, rec.Body.String())
	}
	id := decodeJSONBody(t, rec)["id"].(string)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec = env.doRequest(method, "/assets/"+id, nil, "", nil, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s asset = %d", method, rec.Code)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
			t.Errorf("%s asset CSP = %q", method, got)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s asset missing nosniff", method)
		}
		if method == http.MethodHead && rec.Body.Len() != 0 {
			t.Errorf("HEAD asset body = %d bytes", rec.Body.Len())
		}
	}
}

func TestAnonymousLargeMultipartUploadRejectedBeforeParsing(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	csrf, csrfCookie := env.anonCSRF()
	body, ct := multipartUpload(t, "file", "x.txt", []byte("hello"))
	// An anonymous multipart POST using only a form-field CSRF token must be
	// rejected without buffering the upload; header CSRF still reaches 401.
	rec := env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{csrfCookie}, nil, "")
	if rec.Code != http.StatusForbidden || decodeJSONBody(t, rec)["code"] != "invalid_csrf" {
		t.Fatalf("anonymous form-token upload = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{csrfCookie}, map[string]string{"X-CSRF-Token": csrf}, "")
	if rec.Code != http.StatusUnauthorized || decodeJSONBody(t, rec)["code"] != "unauthorized" {
		t.Fatalf("anonymous header-token upload = %d body=%s", rec.Code, rec.Body.String())
	}
	// A huge urlencoded body on the same endpoint is also rejected before
	// ParseForm can allocate it for an unauthenticated caller.
	huge := bytes.Repeat([]byte("a"), 3<<20)
	rec = env.doRequest(http.MethodPost, "/api/assets", huge, "application/x-www-form-urlencoded", []*http.Cookie{csrfCookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous urlencoded /api/assets = %d, want 403", rec.Code)
	}
}

func TestAssetFilenameAndPolyglotSecurityHeaders(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// PNG polyglot with appended HTML is still stored/served as image/png
	// with nosniff and a sandboxed CSP, never as an HTML document.
	poly := append(append([]byte{}, tinyPNG(t)...), []byte("<html><script>alert(1)</script></html>")...)
	rec := env.uploadAsset(sess, cookie, "polyglot.png", poly)
	if rec.Code != http.StatusCreated {
		t.Fatalf("polyglot upload = %d body=%s", rec.Code, rec.Body.String())
	}
	id := decodeJSONBody(t, rec)["id"].(string)
	rec = env.get("/assets/" + id)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("polyglot serve = %d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Errorf("polyglot headers = %v", rec.Header())
	}

	// CRLF/quote in the filename cannot inject headers or break the quoted
	// Content-Disposition value.
	rec = env.uploadAsset(sess, cookie, "evil\r\nX-Injected: 1\"q.png", tinyPNG(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("weird filename upload = %d body=%s", rec.Code, rec.Body.String())
	}
	id = decodeJSONBody(t, rec)["id"].(string)
	rec = env.get("/assets/" + id)
	cd := rec.Header().Get("Content-Disposition")
	if strings.ContainsAny(cd, "\r\n") || rec.Header().Get("X-Injected") != "" {
		t.Fatalf("Content-Disposition header injection: %q headers=%v", cd, rec.Header())
	}
	if !strings.HasPrefix(cd, `inline; filename="`) || !strings.Contains(cd, `\"`) {
		t.Errorf("Content-Disposition not safely quoted: %q", cd)
	}
	// Path components and backslashes are stripped to a basename.
	rec = env.uploadAsset(sess, cookie, "..\\..\\dir/pixel.png", tinyPNG(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("path filename upload = %d body=%s", rec.Code, rec.Body.String())
	}
	id = decodeJSONBody(t, rec)["id"].(string)
	rec = env.get("/assets/" + id)
	if cd := rec.Header().Get("Content-Disposition"); cd != `inline; filename="pixel.png"` {
		t.Errorf("basename disposition = %q", cd)
	}

	// Forbidden content/extension combinations never become assets.
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"x.svg", tinyPNG(t)},
		{"x.html", tinyPNG(t)},
		{"x.xml", []byte("<?xml version=\"1.0\"?><root/>")},
		{"x.js", []byte("alert(1)")},
		{"x.php", []byte("<?php echo 1; ?>")},
		{"x.exe", []byte("MZ\x90\x00")},
		{"x.svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"><script>alert(1)</script></svg>")},
		{"x.md", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"><script>alert(1)</script></svg>")},
	} {
		rec := env.uploadAsset(sess, cookie, tc.name, tc.data)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("upload %s = %d, want 415 body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}
}

func TestReservedActionSegmentsRejectedByCreateForm(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")
	for _, p := range []string{"foo/create", "foo/diff/bar", "foo/diff/1/2", "foo/edit", "foo/history"} {
		rec := env.postForm(sess, cookie, "/create", url.Values{"path": {p}, "title": {"Bad"}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST /create path=%q = %d, want 400", p, rec.Code)
		}
	}
	// A page whose final segment is diff remains valid (legacy content).
	rec := env.postForm(sess, cookie, "/create", url.Values{"path": {"legacy/diff"}, "title": {"Legacy Diff"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/legacy/diff/edit" {
		t.Fatalf("POST /create legacy/diff = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHeartbeatIsBoundToLockOwner(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	aliceSess, aliceCookie := env.sessionFor("author-aaaaaa")
	bobSess, bobCookie := env.sessionFor("author-bbbbbb")
	env.publishPage("docs/lock", "author-aaaaaa", "Locked", nil, "<!-- block:block-b1 -->\nBody\n")
	rec := env.get("/docs/lock/edit", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("alice edit = %d", rec.Code)
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	pageID := cfg["pageId"].(string)
	token := cfg["token"].(string)
	rec = env.postJSON(aliceSess, aliceCookie, "/api/heartbeat", map[string]any{"page_id": pageID, "token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("alice heartbeat = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postJSON(bobSess, bobCookie, "/api/heartbeat", map[string]any{"page_id": pageID, "token": token})
	if rec.Code != http.StatusForbidden || decodeJSONBody(t, rec)["code"] != "forbidden" {
		t.Fatalf("bob heartbeat with alice token = %d body=%s", rec.Code, rec.Body.String())
	}
}

func uploadMultipartWithParts(t *testing.T, fields int, includeFile bool) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for i := 0; i < fields; i++ {
		if err := w.WriteField("meta", "value"); err != nil {
			t.Fatal(err)
		}
	}
	if includeFile {
		part, err := w.CreateFormFile("file", "pixel.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(tinyPNG(t)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func TestUploadRejectsTooManyMultipartParts(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) { c.maxAssetBytes = 512 })
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	body, ct := uploadMultipartWithParts(t, maxUploadMultipartParts, true)
	rec := env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie},
		map[string]string{"X-CSRF-Token": sess.CSRFToken}, "")
	if rec.Code != http.StatusBadRequest || decodeJSONBody(t, rec)["code"] != "invalid_upload" {
		t.Fatalf("too many multipart parts = %d body=%s", rec.Code, rec.Body.String())
	}
	if entries, err := os.ReadDir(filepath.Join(env.dir, "upload-jobs", "staging")); err != nil || len(entries) != 0 {
		t.Fatalf("staging leftovers after rejected flood: %v err=%v", entries, err)
	}

	// The limit boundary still accepts a normal multipart request with a few
	// metadata fields before the file part.
	body, ct = uploadMultipartWithParts(t, 3, true)
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie},
		map[string]string{"X-CSRF-Token": sess.CSRFToken}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("multipart with metadata fields = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCSRFMultipartFormTempFilesAreCleanedUp(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)
	env := newTestEnv(t, func(c *envConfig) { c.maxAssetBytes = 4 << 20 })
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	build := func(csrf string) ([]byte, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		if err := w.WriteField("csrf_token", csrf); err != nil {
			t.Fatal(err)
		}
		part, err := w.CreateFormFile("other", "blob.bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(bytes.Repeat([]byte("a"), (1<<20)+4096)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes(), w.FormDataContentType()
	}

	// Valid form token falls into ParseMultipartForm (>1 MiB spills to a temp
	// file); handler returns 400 missing file, and the temp file must be gone.
	body, ct := build(sess.CSRFToken)
	rec := env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusBadRequest || decodeJSONBody(t, rec)["code"] != "missing_file" {
		t.Fatalf("form-token upload without file field = %d body=%s", rec.Code, rec.Body.String())
	}
	assertNoMultipartTempFiles(t, tmpDir)

	// Invalid form token also parsed the body; cleanup must run on rejection.
	body, ct = build("wrong-csrf-token")
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("invalid form-token upload = %d body=%s", rec.Code, rec.Body.String())
	}
	assertNoMultipartTempFiles(t, tmpDir)
}

func assertNoMultipartTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "multipart-") {
			t.Fatalf("multipart temp file leaked after request: %s", filepath.Join(dir, entry.Name()))
		}
	}
}
