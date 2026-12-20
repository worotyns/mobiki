package assets

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
)

// 1x1 transparent PNG.
var pngBytes = func() []byte {
	b, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	if err != nil {
		panic(err)
	}
	return b
}()

var jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
var gifBytes = []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
var webpBytes = []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")

var mp3ID3Bytes = append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), make([]byte, 32)...)
var mp3FrameBytes = []byte{0xFF, 0xFB, 0x90, 0x64, 0x00, 0x00, 0x00, 0x00}
var oggAudioBytes = append([]byte("OggS\x00\x02"), append([]byte("\x01vorbis"), make([]byte, 40)...)...)
var oggVideoBytes = append([]byte("OggS\x00\x02"), append([]byte("\x80theora"), make([]byte, 40)...)...)
var wavBytes = append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 24)...)
var zipBytes = []byte("PK\x03\x04\x14\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
var pdfBytes = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")

func mp4Bytes(brand string) []byte {
	// Complete 24-byte ftyp box so http.DetectContentType recognizes it.
	b := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}
	b = append(b, []byte(brand)...)
	b = append(b, 0, 0, 0, 0)
	b = append(b, []byte("isom")...)
	b = append(b, []byte("mp41")...)
	return b
}

var mp4VideoBytes = mp4Bytes("isom")
var mp4AudioBytes = mp4Bytes("M4A ")
var webmBytes = append([]byte{0x1A, 0x45, 0xDF, 0xA3}, make([]byte, 40)...)

func newTestStore(t *testing.T, maxBytes int64) (*Store, string) {
	t.Helper()
	dataDir := t.TempDir()
	s, err := NewStore(dataDir, maxBytes)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s, dataDir
}

func assertNoTempDirs(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), tmpDirPrefix) {
			t.Errorf("temporary path left behind: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func TestNewStoreCreatesLayoutAndDefaults(t *testing.T) {
	s, dataDir := newTestStore(t, 0)
	if s.maxBytes != DefaultMaxBytes {
		t.Fatalf("maxBytes = %d, want %d", s.maxBytes, DefaultMaxBytes)
	}
	if s.maxVideoBytes != DefaultMaxVideoBytes {
		t.Fatalf("maxVideoBytes = %d, want %d", s.maxVideoBytes, DefaultMaxVideoBytes)
	}
	if DefaultMaxVideoBytes != 250*1024*1024 {
		t.Fatalf("DefaultMaxVideoBytes = %d, want 250 MiB", DefaultMaxVideoBytes)
	}
	for _, kind := range assetKinds {
		fi, err := os.Stat(filepath.Join(dataDir, "assets", kind))
		if err != nil || !fi.IsDir() {
			t.Fatalf("missing kind dir %s: %v", kind, err)
		}
	}
	s2, _ := newTestStore(t, -5)
	if s2.maxBytes != DefaultMaxBytes {
		t.Fatalf("negative maxBytes should use default, got %d", s2.maxBytes)
	}
	if _, err := NewStore("", 0); err == nil {
		t.Fatal("expected error for empty data dir")
	}
}

func TestSaveLoadImages(t *testing.T) {
	cases := []struct {
		name      string
		file      string
		content   []byte
		wantType  string
		wantExt   string
		createdBy string
	}{
		{"fmt.Sprintf", "photo.png", pngBytes, "image/png", ".png", "author-abcdef123456"},
		{"jpeg", "photo.jpeg", jpegBytes, "image/jpeg", ".jpeg", "author-1"},
		{"gif", "anim.gif", gifBytes, "image/gif", ".gif", "author-1"},
		{"webp", "pic.webp", webpBytes, "image/webp", ".webp", "author-1"},
	}
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, tc := range cases {
		tc := tc
		t.Run(fmt.Sprintf("case%d-%s", i, tc.wantType), func(t *testing.T) {
			s, dataDir := newTestStore(t, 0)
			s.now = func() time.Time { return fixed }
			meta, err := s.Save(bytes.NewReader(tc.content), tc.file, tc.createdBy)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if meta.SchemaVersion != model.SchemaVersion {
				t.Errorf("schema version = %d", meta.SchemaVersion)
			}
			if !strings.HasPrefix(meta.AssetID, "asset-") || len(meta.AssetID) < len("asset-")+12 {
				t.Errorf("bad asset id %q", meta.AssetID)
			}
			if meta.Kind != "images" {
				t.Errorf("kind = %q", meta.Kind)
			}
			if meta.Filename != tc.file {
				t.Errorf("filename = %q, want %q", meta.Filename, tc.file)
			}
			if meta.ContentType != tc.wantType {
				t.Errorf("content type = %q, want %q", meta.ContentType, tc.wantType)
			}
			if meta.Size != int64(len(tc.content)) {
				t.Errorf("size = %d, want %d", meta.Size, len(tc.content))
			}
			if !meta.CreatedAt.Equal(fixed) {
				t.Errorf("created at = %v, want %v", meta.CreatedAt, fixed)
			}
			if meta.CreatedBy != tc.createdBy {
				t.Errorf("created by = %q, want %q", meta.CreatedBy, tc.createdBy)
			}
			if filepath.Ext(meta.Filename) != tc.wantExt {
				t.Errorf("ext = %q, want %q", filepath.Ext(meta.Filename), tc.wantExt)
			}

			// Structure: assets/images/<id>/{content,asset.json}.
			assetDir := filepath.Join(dataDir, "assets", "images", meta.AssetID)
			stored, err := os.ReadFile(filepath.Join(assetDir, "content"))
			if err != nil {
				t.Fatalf("read content: %v", err)
			}
			if !bytes.Equal(stored, tc.content) {
				t.Errorf("stored content differs")
			}
			entries, err := os.ReadDir(assetDir)
			if err != nil {
				t.Fatalf("read asset dir: %v", err)
			}
			if len(entries) != 2 {
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Fatalf("asset dir entries = %v, want content and asset.json", names)
			}

			// Meta JSON is readable and has the expected contract.
			raw, err := os.ReadFile(filepath.Join(assetDir, "asset.json"))
			if err != nil {
				t.Fatalf("read meta: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("decode meta json: %v", err)
			}
			for _, key := range []string{"schema_version", "asset_id", "kind", "filename", "content_type", "size", "created_at", "created_by"} {
				if _, ok := decoded[key]; !ok {
					t.Errorf("meta json missing key %q", key)
				}
			}

			// Stable ID: loading by ID returns the same metadata and bytes.
			loaded, err := s.LoadMeta(meta.AssetID)
			if err != nil {
				t.Fatalf("LoadMeta: %v", err)
			}
			if loaded.AssetID != meta.AssetID || loaded.ContentType != meta.ContentType || loaded.Filename != meta.Filename || loaded.Size != meta.Size {
				t.Errorf("loaded meta differs: %+v vs %+v", loaded, meta)
			}
			openedMeta, f, err := s.OpenContent(meta.AssetID)
			if err != nil {
				t.Fatalf("OpenContent: %v", err)
			}
			data, err := io.ReadAll(f)
			if err != nil {
				t.Fatalf("read opened content: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if openedMeta.AssetID != meta.AssetID {
				t.Errorf("opened meta id = %q", openedMeta.AssetID)
			}
			if !bytes.Equal(data, tc.content) {
				t.Errorf("opened content differs")
			}
			assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
		})
	}
}

func TestSaveAudioVideoAttachments(t *testing.T) {
	cases := []struct {
		file     string
		content  []byte
		wantKind string
		wantType string
	}{
		{"sound.mp3", mp3ID3Bytes, "audio", "audio/mpeg"},
		{"frame.mp3", mp3FrameBytes, "audio", "audio/mpeg"},
		{"sound.ogg", oggAudioBytes, "audio", "audio/ogg"},
		{"sound.opus", append([]byte("OggS\x00\x02"), append([]byte("OpusHead"), make([]byte, 20)...)...), "audio", "audio/ogg"},
		{"sound.wav", wavBytes, "audio", "audio/wav"},
		{"sound.m4a", mp4AudioBytes, "audio", "audio/mp4"},
		{"clip.mp4", mp4VideoBytes, "video", "video/mp4"},
		{"clip.webm", webmBytes, "video", "video/webm"},
		{"clip.ogv", oggVideoBytes, "video", "video/ogg"},
		// Ogg with no explicit codec marker falls back to extension hint.
		{"ambiguous.ogv", []byte("OggS\x00\x02\x00\x00\x00"), "video", "video/ogg"},
		{"doc.pdf", pdfBytes, "attachments", "application/pdf"},
		{"notes.txt", []byte("hello mobiki\n"), "attachments", "text/plain"},
		{"readme.md", []byte("# Notes\n"), "attachments", "text/plain"},
		{"archive.zip", zipBytes, "attachments", "application/zip"},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			s, dataDir := newTestStore(t, 0)
			meta, err := s.Save(strings.NewReader(string(tc.content)), tc.file, "author-1")
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if meta.Kind != tc.wantKind || meta.ContentType != tc.wantType {
				t.Fatalf("got kind=%q type=%q, want kind=%q type=%q", meta.Kind, meta.ContentType, tc.wantKind, tc.wantType)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "assets", tc.wantKind, meta.AssetID, "content")); err != nil {
				t.Fatalf("content not in expected kind dir: %v", err)
			}
			gotMeta, f, err := s.OpenContent(meta.AssetID)
			if err != nil {
				t.Fatalf("OpenContent: %v", err)
			}
			data, _ := io.ReadAll(f)
			_ = f.Close()
			if gotMeta.Kind != tc.wantKind || !bytes.Equal(data, tc.content) {
				t.Fatalf("round trip mismatch")
			}
		})
	}
}

func TestFilenameSanitization(t *testing.T) {
	s, _ := newTestStore(t, 0)
	cases := []struct {
		in   string
		want string
	}{
		{"../../evil.png", "evil.png"},
		{`..\..\evil.png`, "evil.png"},
		{"/etc/passwd/evil.png", "evil.png"},
		{"dir/sub/photo.png", "photo.png"},
		{"bad\x00\x01\nname.png", "badname.png"},
		{"  spaced.png  ", "spaced.png"},
		{"trailing.png...", "trailing.png"},
		{"", "attachment.png"},
		{"..", "attachment.png"},
		{"../../", "attachment.png"},
		{"   ", "attachment.png"},
	}
	for _, tc := range cases {
		meta, err := s.Save(bytes.NewReader(pngBytes), tc.in, "author-1")
		if err != nil {
			t.Fatalf("Save(%q): %v", tc.in, err)
		}
		if meta.Filename != tc.want {
			t.Errorf("Save(%q) filename = %q, want %q", tc.in, meta.Filename, tc.want)
		}
		if strings.ContainsAny(meta.Filename, `/\`) || strings.ContainsAny(meta.Filename, "\x00\n\r") {
			t.Errorf("unsafe filename stored: %q", meta.Filename)
		}
	}

	// Empty fallback for attachments uses the readable "attachment" name;
	// attachments without an extension are accepted.
	textMeta, err := s.Save(strings.NewReader("plain text"), "..", "author-1")
	if err != nil {
		t.Fatalf("Save fallback text: %v", err)
	}
	if textMeta.Filename != "attachment" {
		t.Errorf("fallback filename = %q, want attachment", textMeta.Filename)
	}
	if _, f, err := s.OpenContent(textMeta.AssetID); err != nil {
		t.Fatalf("OpenContent extensionless attachment: %v", err)
	} else {
		_ = f.Close()
	}
	noExtMeta, err := s.Save(bytes.NewReader(pdfBytes), "report", "author-1")
	if err != nil {
		t.Fatalf("Save extensionless PDF: %v", err)
	}
	if noExtMeta.Filename != "report" || noExtMeta.ContentType != "application/pdf" {
		t.Errorf("unexpected extensionless PDF meta: %+v", noExtMeta)
	}

	// Very long names are truncated but preserve the extension.
	long := strings.Repeat("a", 400) + ".png"
	meta, err := s.Save(bytes.NewReader(pngBytes), long, "author-1")
	if err != nil {
		t.Fatalf("Save long: %v", err)
	}
	if len(meta.Filename) > maxFilenameBytes {
		t.Errorf("filename too long: %d bytes", len(meta.Filename))
	}
	if !strings.HasSuffix(meta.Filename, ".png") {
		t.Errorf("truncated filename lost extension: %q", meta.Filename)
	}
	if meta.Filename != sanitizeFilename(meta.Filename) {
		t.Errorf("stored filename is not stable under sanitization: %q", meta.Filename)
	}
}

func TestSaveRejectsUnsupported(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		content []byte
	}{
		{"html file", "evil.html", []byte("<!DOCTYPE html><html><body>hi</body></html>")},
		{"html sniffed as text", "evil.txt", []byte("<!DOCTYPE html><html><body>hi</body></html>")},
		{"html sniffed no ext", "evil", []byte("<html><body>x</body></html>")},
		{"svg extension", "evil.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		{"svg disguised as png extension", "evil.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		{"svg disguised as txt extension", "evil.txt", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		{"js", "evil.js", []byte("alert(1)")},
		{"mjs", "evil.mjs", []byte("export default 1")},
		{"css", "evil.css", []byte("body{}")},
		{"xml extension", "evil.xml", []byte("<?xml version=\"1.0\"?><root/>")},
		{"xml content as txt", "evil.txt", []byte("<?xml version=\"1.0\"?><root/>")},
		{"php", "evil.php", []byte("<?php echo 1; ?>")},
		{"shell", "evil.sh", []byte("#!/bin/sh\necho hi")},
		{"exe extension", "evil.exe", []byte("MZ\x90\x00")},
		{"exe content as txt", "evil.txt", []byte("MZ\x90\x00\x03\x00\x00\x00")},
		{"elf content as txt", "evil.txt", append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 32)...)},
		{"xhtml", "evil.xhtml", []byte("<html></html>")},
		{"svgz", "evil.svgz", []byte{0x1f, 0x8b, 0x08, 0x00}},
		{"reserved/unknown mime", "evil.bin", []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x08}},
		{"gzip unknown", "evil.gz", []byte{0x1f, 0x8b, 0x08, 0x00}},
		{"postscript unknown", "evil.ps", []byte("%!PS-Adobe-3.0\n")},
		{"empty png", "empty.png", nil},
		{"empty text", "empty.txt", []byte{}},
		{"mismatch png content jpg ext", "photo.jpg", pngBytes},
		{"mismatch jpeg content png ext", "photo.png", jpegBytes},
		{"mismatch text content png ext", "photo.png", []byte("just text")},
		{"mismatch pdf content txt ext", "doc.txt", pdfBytes},
		{"missing extension", "photo", pngBytes},
		{"html ext with png content", "evil.html", pngBytes},
		{"svg ext with png content", "evil.svg", pngBytes},
		{"js ext with text content", "evil.js", []byte("plain text")},
		{"exe ext with png content", "evil.exe", pngBytes},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, dataDir := newTestStore(t, 0)
			meta, err := s.Save(bytes.NewReader(tc.content), tc.file, "author-1")
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("Save(%q) = (%+v, %v), want ErrUnsupported", tc.file, meta, err)
			}
			// No asset directories or temp files should be left behind.
			for _, kind := range assetKinds {
				entries, err := os.ReadDir(filepath.Join(dataDir, "assets", kind))
				if err != nil {
					t.Fatalf("read kind dir: %v", err)
				}
				if len(entries) != 0 {
					t.Fatalf("kind %s not empty after rejected upload: %v", kind, entries)
				}
			}
		})
	}
}

func TestSaveRejectsTooLarge(t *testing.T) {
	s, dataDir := newTestStore(t, 32)
	tooBig := bytes.Repeat([]byte("a"), 33)
	if _, err := s.Save(bytes.NewReader(tooBig), "big.txt", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
	// Exactly maxBytes is accepted.
	data := bytes.Repeat([]byte("a"), 32)
	meta, err := s.Save(bytes.NewReader(data), "ok.txt", "author-1")
	if err != nil {
		t.Fatalf("Save at limit: %v", err)
	}
	if meta.Size != 32 {
		t.Fatalf("size = %d", meta.Size)
	}
	// Oversized upload does not create assets.
	entries, err := os.ReadDir(filepath.Join(dataDir, "assets", "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != meta.AssetID {
		t.Fatalf("unexpected attachments dir entries: %v", entries)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestSaveReadError(t *testing.T) {
	s, _ := newTestStore(t, 0)
	_, err := s.Save(failingReader{}, "a.txt", "author-1")
	if err == nil || errors.Is(err, ErrUnsupported) || errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected read error, got %v", err)
	}
}

// generatedReader yields a fixed total number of bytes lazily without holding
// the whole payload in memory. It can inject a read error at a byte offset.
type generatedReader struct {
	header []byte
	total  int64
	offset int64
	errAt  int64
	reads  int64
}

func (g *generatedReader) Read(p []byte) (int, error) {
	if g.errAt > 0 && g.offset >= g.errAt {
		return 0, errors.New("stream boom")
	}
	if g.offset >= g.total {
		return 0, io.EOF
	}
	n := int64(len(p))
	maxChunk := int64(4096)
	if n > maxChunk {
		n = maxChunk
	}
	if remaining := g.total - g.offset; n > remaining {
		n = remaining
	}
	if g.errAt > 0 && g.offset+n > g.errAt {
		n = g.errAt - g.offset
	}
	for i := int64(0); i < n; i++ {
		if g.offset < int64(len(g.header)) {
			p[i] = g.header[g.offset]
		} else {
			p[i] = 'x'
		}
		g.offset++
	}
	g.reads++
	return int(n), nil
}

func TestSaveVideoUsesSeparateLimit(t *testing.T) {
	dataDir := t.TempDir()
	const assetLimit int64 = 32
	const videoLimit int64 = 128
	s, err := NewStore(dataDir, assetLimit, WithMaxVideoBytes(videoLimit))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Image over the general asset limit is rejected.
	if _, err := s.Save(bytes.NewReader(pngBytes), "big.png", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("image over asset limit: got %v, want ErrTooLarge", err)
	}
	// Same size as video is accepted under the video limit.
	video := append(append([]byte{}, webmBytes...), make([]byte, 40)...)
	if len(video) <= int(assetLimit) || len(video) > int(videoLimit) {
		t.Fatalf("test video size %d out of range", len(video))
	}
	meta, err := s.Save(bytes.NewReader(video), "clip.webm", "author-1")
	if err != nil {
		t.Fatalf("Save video under video limit: %v", err)
	}
	if meta.Kind != "video" || meta.Size != int64(len(video)) || meta.ContentType != "video/webm" {
		t.Fatalf("video meta = %+v", meta)
	}
	_, f, err := s.OpenContent(meta.AssetID)
	if err != nil {
		t.Fatalf("OpenContent: %v", err)
	}
	got, _ := io.ReadAll(f)
	_ = f.Close()
	if !bytes.Equal(got, video) {
		t.Fatal("stored video content differs")
	}

	// Video over max_video_bytes is rejected with cleanup.
	tooBig := append(append([]byte{}, webmBytes...), make([]byte, int(videoLimit))...)
	if _, err := s.Save(bytes.NewReader(tooBig), "huge.webm", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("video over limit: got %v, want ErrTooLarge", err)
	}
	// A non-video file between the two limits is rejected by its own limit.
	text := bytes.Repeat([]byte("a"), 64)
	if _, err := s.Save(bytes.NewReader(text), "notes.txt", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("text over asset limit: got %v, want ErrTooLarge", err)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
	entries, err := os.ReadDir(filepath.Join(dataDir, "assets", "video"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != meta.AssetID {
		t.Fatalf("unexpected video dir entries: %v", entries)
	}
	for _, kind := range []string{"images", "audio", "attachments"} {
		entries, err := os.ReadDir(filepath.Join(dataDir, "assets", kind))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("kind %s not empty after rejected uploads: %v", kind, entries)
		}
	}
}

func TestSaveStreamsLargeUploadInBoundedMemory(t *testing.T) {
	const limit int64 = 1 << 20
	dataDir := t.TempDir()
	s, err := NewStore(dataDir, 64, WithMaxVideoBytes(limit))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	// Exactly at the limit is accepted; the reader only produces chunks.
	exact := &generatedReader{header: webmBytes, total: limit}
	meta, err := s.Save(exact, "exact.webm", "author-1")
	if err != nil {
		t.Fatalf("Save at limit: %v", err)
	}
	if meta.Kind != "video" || meta.Size != limit {
		t.Fatalf("meta = %+v", meta)
	}
	if exact.reads == 0 || exact.reads > 2048 {
		t.Fatalf("unexpected read calls: %d", exact.reads)
	}

	// Oversized stream is rejected after reading only limit+1 bytes and leaves
	// no temporary or asset directories behind.
	over := &generatedReader{header: webmBytes, total: limit * 4}
	if _, err := s.Save(over, "over.webm", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Save over limit: got %v, want ErrTooLarge", err)
	}
	if over.offset != limit+1 {
		t.Fatalf("read %d bytes, want limit+1=%d", over.offset, limit+1)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
	entries, err := os.ReadDir(filepath.Join(dataDir, "assets", "video"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != meta.AssetID {
		t.Fatalf("unexpected video dir entries after oversized stream: %v", entries)
	}

	// A read error after the sniff window rejects the upload and cleans staging.
	bad := &generatedReader{header: webmBytes, total: limit, errAt: 128 << 10}
	if _, err := s.Save(bad, "broken.webm", "author-1"); err == nil || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnsupported) {
		t.Fatalf("mid-stream read error = %v", err)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
	entries, err = os.ReadDir(filepath.Join(dataDir, "assets", "video"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("unexpected video dir entries after read error: %v", entries)
	}
}

func TestLoadMetaAndOpenContentErrors(t *testing.T) {
	s, dataDir := newTestStore(t, 0)

	// Missing asset with a valid-format ID.
	missingID := "asset-0123456789abcdef"
	if _, err := s.LoadMeta(missingID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadMeta missing = %v, want ErrNotFound", err)
	}
	if _, _, err := s.OpenContent(missingID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("OpenContent missing = %v, want ErrNotFound", err)
	}

	// Invalid IDs / traversal.
	badIDs := []string{
		"",
		"asset-",
		"asset-short",
		"asset-../../etc/passwd",
		"../asset-abcdef123456",
		"asset-ABCDEF123456",
		"asset-abcdef123456/../../etc/passwd",
		"pages/asset-abcdef123456",
		"asset-abcdef123456\x00",
	}
	for _, id := range badIDs {
		if _, err := s.LoadMeta(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("LoadMeta(%q) = %v, want ErrInvalidID", id, err)
		}
		if _, _, err := s.OpenContent(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("OpenContent(%q) = %v, want ErrInvalidID", id, err)
		}
	}

	// Corrupt asset.json.
	meta, err := s.Save(bytes.NewReader(pngBytes), "cat.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	assetDir := filepath.Join(dataDir, "assets", "images", meta.AssetID)
	metaPath := filepath.Join(assetDir, "asset.json")
	if err := os.WriteFile(metaPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadMeta(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("LoadMeta corrupt json = %v, want ErrCorrupt", err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenContent corrupt json = %v, want ErrCorrupt", err)
	}

	// Corrupt metadata field (mismatched ID).
	badMeta := *meta
	badMeta.AssetID = "asset-ffffffffffffffff"
	if err := os.WriteFile(metaPath, mustJSON(t, &badMeta), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadMeta(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("LoadMeta mismatched id = %v, want ErrCorrupt", err)
	}

	// Restore good meta, then tamper with content sizes.
	if err := os.WriteFile(metaPath, mustJSON(t, meta), 0o644); err != nil {
		t.Fatal(err)
	}
	contentPath := filepath.Join(assetDir, "content")
	if err := os.WriteFile(contentPath, pngBytes[:len(pngBytes)-1], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenContent truncated content = %v, want ErrCorrupt", err)
	}
	if err := os.WriteFile(contentPath, append(append([]byte{}, pngBytes...), 0x00), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenContent oversized content = %v, want ErrCorrupt", err)
	}
	// Missing content.
	if err := os.Remove(contentPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenContent missing content = %v, want ErrCorrupt", err)
	}

	// Missing asset.json in an existing asset directory.
	meta2, err := s.Save(bytes.NewReader(pngBytes), "dog.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dataDir, "assets", "images", meta2.AssetID, "asset.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadMeta(meta2.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("LoadMeta missing asset.json = %v, want ErrCorrupt", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestSymlinkRejection(t *testing.T) {
	s, dataDir := newTestStore(t, 0)
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	meta, err := s.Save(bytes.NewReader(pngBytes), "cat.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	contentPath := filepath.Join(dataDir, "assets", "images", meta.AssetID, "content")
	if err := os.Remove(contentPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, contentPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); err == nil {
		t.Fatal("OpenContent accepted symlinked content")
	}

	// Symlinked asset directory under a kind dir.
	meta2, err := s.Save(bytes.NewReader(pngBytes), "dog.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	assetDir2 := filepath.Join(dataDir, "assets", "images", meta2.AssetID)
	if err := os.RemoveAll(assetDir2); err != nil {
		t.Fatal(err)
	}
	fakeOutside := filepath.Join(outside, "asset")
	if err := os.MkdirAll(fakeOutside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeOutside, "asset.json"), mustJSON(t, meta2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeOutside, "content"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fakeOutside, assetDir2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadMeta(meta2.AssetID); err == nil {
		t.Fatal("LoadMeta accepted symlinked asset directory")
	}
	if _, _, err := s.OpenContent(meta2.AssetID); err == nil {
		t.Fatal("OpenContent accepted symlinked asset directory")
	}

	// A symlinked metadata file is also rejected.
	meta3, err := s.Save(bytes.NewReader(pngBytes), "bird.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	metaPath3 := filepath.Join(dataDir, "assets", "images", meta3.AssetID, "asset.json")
	if err := os.Remove(metaPath3); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "asset.json"), metaPath3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadMeta(meta3.AssetID); err == nil {
		t.Fatal("LoadMeta accepted symlinked asset.json")
	}
}

func TestNewStoreRejectsSymlinkKindDir(t *testing.T) {
	dataDir := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dataDir, "assets", "images")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(dataDir, 0); err == nil {
		t.Fatal("NewStore accepted symlinked images dir")
	}
}

func TestNewStoreCleansStaleTempDirs(t *testing.T) {
	dataDir := t.TempDir()
	stale := filepath.Join(dataDir, "assets", "images", ".tmp-stale123")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "content"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(dataDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale temp dir not cleaned: %v", err)
	}
	meta, err := s.Save(bytes.NewReader(pngBytes), "cat.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenContent(meta.AssetID); err != nil {
		t.Fatal(err)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
}

func TestConcurrentSavesUniqueIDs(t *testing.T) {
	s, dataDir := newTestStore(t, 0)
	const n = 24
	var wg sync.WaitGroup
	ids := make(chan string, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			meta, err := s.Save(bytes.NewReader(pngBytes), fmt.Sprintf("img-%d.png", i), "author-1")
			if err != nil {
				errs <- err
				return
			}
			ids <- meta.AssetID
		}(i)
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Save: %v", err)
	}
	seen := make(map[string]struct{})
	for id := range ids {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate asset id %q", id)
		}
		seen[id] = struct{}{}
		if _, f, err := s.OpenContent(id); err != nil {
			t.Fatalf("OpenContent(%s): %v", id, err)
		} else {
			_ = f.Close()
		}
	}
	if len(seen) != n {
		t.Fatalf("saved %d unique assets, want %d", len(seen), n)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
}

func TestDetectContentTypeAudioWavVariants(t *testing.T) {
	// Canonicalization of wav MIME aliases and stripping of media type params.
	wav := append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 24)...)
	if got := detectContentType(wav, ".wav"); got != "audio/wav" {
		t.Fatalf("wav detect = %q", got)
	}
	// Minimal valid-looking SVG content doesn't sniff to an allowed type;
	// ensure raw sniffing never produces an allowed type for it.
	if got := detectContentType([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), ".txt"); got == "image/png" {
		t.Fatalf("unexpected svg detection %q", got)
	}
}
