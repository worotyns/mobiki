package web

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

const tinyPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(tinyPNGBase64)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	return data
}

func TestAssetUploadServeAndRejections(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) { c.maxAssetBytes = 512 })
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	png := tinyPNG(t)
	rec := env.uploadAsset(sess, cookie, "pixel image.png", png)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload png = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSONBody(t, rec)
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "asset-") {
		t.Fatalf("asset id = %q", id)
	}
	if out["url"] != "/assets/"+id || out["kind"] != "image" || out["content_type"] != "image/png" || out["size"] != float64(len(png)) {
		t.Fatalf("upload response = %v", out)
	}

	// Serve image inline with headers and exact content.
	rec = env.get("/assets/" + id)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET asset = %d", rec.Code)
	}
	if rec.Body.Bytes() == nil || !bytes.Equal(rec.Body.Bytes(), png) {
		t.Fatal("served asset content differs")
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("asset Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(png)) {
		t.Errorf("asset Content-Length = %q, want %d", got, len(png))
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "inline; filename=\"") || !strings.Contains(got, "pixel image.png") {
		t.Errorf("asset Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("asset missing nosniff")
	}

	// Attachment served with attachment disposition.
	note := []byte("hello attachment text")
	rec = env.uploadAsset(sess, cookie, "note.txt", note)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload txt = %d body=%s", rec.Code, rec.Body.String())
	}
	out = decodeJSONBody(t, rec)
	if out["kind"] != "attachment" || out["content_type"] != "text/plain" {
		t.Fatalf("txt upload response = %v", out)
	}
	noteID := out["id"].(string)
	rec = env.get("/assets/" + noteID)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), note) {
		t.Fatalf("GET note asset = %d", rec.Code)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, `attachment; filename="note.txt"`) {
		t.Errorf("attachment disposition = %q", got)
	}

	// Reject HTML, SVG and mismatched extension/content.
	for _, tc := range []struct {
		name string
		file string
		data []byte
	}{
		{"html", "x.html", []byte("<html><body><script>alert(1)</script></body></html>")},
		{"svg", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		{"html-as-png", "x.png", []byte("<html><body>not png</body></html>")},
		{"js", "x.js", []byte("alert(1)")},
	} {
		rec := env.uploadAsset(sess, cookie, tc.file, tc.data)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("upload %s = %d, want 415 body=%s", tc.name, rec.Code, rec.Body.String())
			continue
		}
		if out := decodeJSONBody(t, rec); out["code"] != "unsupported_media_type" {
			t.Errorf("upload %s code = %v", tc.name, out)
		}
	}

	// Too large (asset exceeds configured max bytes).
	rec = env.uploadAsset(sess, cookie, "big.txt", bytes.Repeat([]byte("a"), 2000))
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("too large upload = %d body=%s", rec.Code, rec.Body.String())
	}
	// Request body larger than max_asset_bytes + overhead is also rejected with 413.
	rec = env.uploadAsset(sess, cookie, "huge.txt", bytes.Repeat([]byte("b"), 2<<20))
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("oversized upload body = %d body=%s", rec.Code, rec.Body.String())
	}

	// Missing file field and malformed multipart.
	body, ct := multipartUpload(t, "other", "x.txt", []byte("hi"))
	reqHeaders := map[string]string{"X-CSRF-Token": sess.CSRFToken}
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, reqHeaders, "")
	if rec.Code != http.StatusBadRequest || decodeJSONBody(t, rec)["code"] != "missing_file" {
		t.Fatalf("missing file upload = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.doRequest(http.MethodPost, "/api/assets", []byte("not multipart"), "text/plain", []*http.Cookie{cookie}, reqHeaders, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed upload = %d", rec.Code)
	}

	// Auth and CSRF requirements.
	anonToken, anonCookie := env.anonCSRF()
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{anonCookie}, map[string]string{"X-CSRF-Token": anonToken}, "")
	if rec.Code != http.StatusUnauthorized || decodeJSONBody(t, rec)["code"] != "unauthorized" {
		t.Fatalf("anonymous upload = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("upload without CSRF = %d", rec.Code)
	}

	// Invalid asset IDs -> 404.
	for _, target := range []string{"/assets/asset-zzzzzzzzzzzz", "/assets/not-an-id", "/assets/" + id + "/extra"} {
		if rec := env.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
}

func TestXSSEscapedAndNoInlineScriptsInScreens(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("xss-page", "author-aaaaaa", `<img src=x onerror=alert(1)>`, nil,
		"<!-- block:block-b1 -->\n<script>alert('xss')</script> and <a href=\"javascript:alert(1)\">raw</a> and regular text\n")

	rec := env.get("/xss-page")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET xss page = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert('xss')</script>") {
		t.Fatal("raw script from page content leaked into HTML")
	}
	if strings.Contains(body, "<img src=x onerror=alert(1)>") {
		t.Fatal("raw title HTML leaked into HTML")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("expected escaped script text in page content")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertSecurityHeaders(t, rec)

	// Search query is escaped.
	rec = env.get(`/search?q=%22%3E%3Cscript%3Ealert(1)%3C/script%3E`)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET search xss = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<script>alert(1)</script>") {
		t.Fatal("search query XSS not escaped")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Check all main screens for inline scripts/styles and CSP headers.
	_, cookie := env.sessionFor("author-aaaaaa")
	screens := []struct {
		target string
		cookie bool
	}{
		{"/", true}, {"/xss-page", true}, {"/xss-page/history", true},
		{"/xss-page/revisions/1", true}, {"/recent", true}, {"/search?q=regular", true},
		{"/login", false}, {"/register", false}, {"/logout", true},
		{"/author/author-aaaaaa", true}, {"/create", true},
	}
	for _, screen := range screens {
		var cookies []*http.Cookie
		if screen.cookie {
			cookies = []*http.Cookie{cookie}
		}
		rec := env.get(screen.target, cookies...)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", screen.target, rec.Code)
			continue
		}
		assertSecurityHeaders(t, rec)
		assertScriptsExternalOrJSON(t, rec.Body.Bytes())
		assertNoInlineHandlers(t, rec.Body.Bytes())
		if strings.Contains(rec.Body.String(), "editor.bundle.js") {
			t.Errorf("screen %s loaded editor bundle", screen.target)
		}
	}
	// Editor screen loads bundle and still has no inline scripts except JSON config.
	rec = env.get("/xss-page/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit = %d", rec.Code)
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
	if !strings.Contains(rec.Body.String(), "editor.bundle.js") {
		t.Error("editor page missing editor bundle")
	}

	// JSON API errors are JSON, HTML errors are HTML.
	rec = env.doRequest(http.MethodDelete, "/api/publish", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("API 405 not JSON: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = env.doRequest(http.MethodDelete, "/recent", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("HTML 405 not HTML: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
