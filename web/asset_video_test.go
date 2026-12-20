package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
)

var testWebMVideo = append([]byte{0x1A, 0x45, 0xDF, 0xA3}, make([]byte, 40)...)

func testMP4Video() []byte {
	b := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}
	b = append(b, []byte("isom")...)
	b = append(b, 0, 0, 0, 0)
	b = append(b, []byte("isom")...)
	b = append(b, []byte("mp41")...)
	return b
}

func TestVideoUploadUsesVideoLimitNotAssetLimit(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 64
		c.maxVideoBytes = 2048
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// A video larger than max_asset_bytes is accepted up to max_video_bytes.
	video := append(append([]byte{}, testWebMVideo...), bytes.Repeat([]byte{0x42}, 1500)...)
	rec := env.uploadAsset(sess, cookie, "clip.webm", video)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload video = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSONBody(t, rec)
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "asset-") {
		t.Fatalf("asset id = %q", id)
	}
	if out["url"] != "/assets/"+id || out["kind"] != "video" || out["content_type"] != "video/webm" || out["size"] != float64(len(video)) {
		t.Fatalf("video upload response = %v", out)
	}
	rec = env.get("/assets/" + id)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET video asset = %d", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), video) {
		t.Fatal("served video content differs")
	}
	if got := rec.Header().Get("Content-Type"); got != "video/webm" {
		t.Errorf("video Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "inline;") {
		t.Errorf("video Content-Disposition = %q", got)
	}

	// MP4 video is also accepted.
	rec = env.uploadAsset(sess, cookie, "clip.mp4", testMP4Video())
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload mp4 = %d body=%s", rec.Code, rec.Body.String())
	}
	if out = decodeJSONBody(t, rec); out["kind"] != "video" || out["content_type"] != "video/mp4" {
		t.Fatalf("mp4 upload response = %v", out)
	}

	// Video over max_video_bytes is rejected with 413 even though the overall
	// request body limit allows more (multipart overhead allowance).
	tooBigVideo := append(append([]byte{}, testWebMVideo...), make([]byte, 2048)...)
	rec = env.uploadAsset(sess, cookie, "huge.webm", tooBigVideo)
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("oversized video upload = %d body=%s", rec.Code, rec.Body.String())
	}

	// An image above max_asset_bytes is still rejected with 413.
	bigImage := append(append([]byte{}, tinyPNG(t)...), make([]byte, 128)...)
	rec = env.uploadAsset(sess, cookie, "big.png", bigImage)
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("oversized image upload = %d body=%s", rec.Code, rec.Body.String())
	}

	// A video whose body exceeds max_video_bytes + multipart allowance is also
	// rejected with 413 through the streaming body limit.
	bodyHuge := append(append([]byte{}, testWebMVideo...), bytes.Repeat([]byte{0x43}, 2<<20)...)
	rec = env.uploadAsset(sess, cookie, "body-huge.webm", bodyHuge)
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("oversized video body upload = %d body=%s", rec.Code, rec.Body.String())
	}

	// Only the two accepted videos remain in the video kind directory and no
	// staging directories are left behind.
	entries := readDirNames(t, env.dir+"/assets/video")
	if len(entries) != 2 {
		t.Fatalf("video dir entries = %v, want 2", entries)
	}
	for _, name := range entries {
		if strings.HasPrefix(name, ".tmp-") {
			t.Fatalf("temporary dir left behind: %s", name)
		}
	}
}

func readDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func multipartUploadWithFields(t *testing.T, fields map[string]string, field, filename string, data []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("WriteField(%s): %v", k, err)
		}
	}
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write multipart: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func TestVideoUploadViaCsrfFormField(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) { c.maxVideoBytes = 2048 })
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	body, ct := multipartUploadWithFields(t, map[string]string{"csrf_token": sess.CSRFToken}, "file", "clip.webm", testWebMVideo)
	rec := env.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload via csrf form field = %d body=%s", rec.Code, rec.Body.String())
	}
	if out := decodeJSONBody(t, rec); out["kind"] != "video" {
		t.Fatalf("upload response = %v", out)
	}
}
