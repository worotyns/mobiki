package markdown

import (
	"reflect"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func TestParseVideoSources(t *testing.T) {
	valid := []struct {
		src      string
		provider string
	}{
		{"/assets/asset-video123456", "asset"},
		{"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", "youtube"},
		{"https://www.youtube-nocookie.com/embed/abc_-9Z", "youtube"},
		{"https://www.youtube-nocookie.com/embed/" + strings.Repeat("A", 64), "youtube"},
		{"https://player.vimeo.com/video/123456", "vimeo"},
		{"https://player.vimeo.com/video/76979871", "vimeo"},
		{"https://player.vimeo.com/video/123456789012345", "vimeo"},
	}
	for _, tc := range valid {
		info, err := ParseVideoSource(tc.src)
		if err != nil {
			t.Errorf("ParseVideoSource(%q) error = %v", tc.src, err)
			continue
		}
		if info.Provider != tc.provider || info.Src != tc.src {
			t.Errorf("ParseVideoSource(%q) = %+v, want provider %q", tc.src, info, tc.provider)
		}
		if !ValidateVideoSrc(tc.src) {
			t.Errorf("ValidateVideoSrc(%q) = false, want true", tc.src)
		}
		md := ":::video\n" + tc.src + "\n:::\n"
		doc, err := Parse(md)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", md, err)
		}
		if len(doc.Blocks) != 1 || doc.Blocks[0].Type != model.BlockVideo || doc.Blocks[0].Src != tc.src {
			t.Fatalf("Parse(%q) blocks = %#v", md, doc.Blocks)
		}
		out, err := Serialize(doc)
		if err != nil {
			t.Fatalf("Serialize(%q) error = %v", tc.src, err)
		}
		if out != md {
			t.Fatalf("Serialize roundtrip = %q, want %q", out, md)
		}
	}

	invalid := []string{
		"",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"http://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
		"http://player.vimeo.com/video/76979871",
		"https://www.youtube.com/embed/dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ",
		"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1",
		"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ#frag",
		"https://user:pass@www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
		"https://user@player.vimeo.com/video/76979871",
		"https://www.youtube-nocookie.com:443/embed/dQw4w9WgXcQ",
		"https://evil.example/embed/dQw4w9WgXcQ",
		"https://www.youtube-nocookie.com.evil.example/embed/dQw4w9WgXcQ",
		"https://www.youtube-nocookie.com/embed/abcde",
		"https://www.youtube-nocookie.com/embed/" + strings.Repeat("A", 65),
		"https://www.youtube-nocookie.com/embed/abc%22onload=1",
		"https://player.vimeo.com/video/12345",
		"https://player.vimeo.com/video/1234567890123456",
		"https://player.vimeo.com/video/76979871?x=1",
		"https://player.vimeo.com/video/76979871/extra",
		"https://player.vimeo.com/video/76979871\" srcdoc=\"<script>alert(1)</script>",
		"https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ\n",
		"/assets/asset-abc",
		"/assets/asset-abcdef123456\" onerror=\"x",
		"//evil.example/embed/dQw4w9WgXcQ",
		"https://vimeo.com/76979871",
	}
	for _, src := range invalid {
		if ValidateVideoSrc(src) {
			t.Errorf("ValidateVideoSrc(%q) = true, want false", src)
		}
		if _, err := ParseVideoSource(src); err == nil {
			t.Errorf("ParseVideoSource(%q) expected error", src)
		}
		if !strings.Contains(src, "\n") {
			if _, err := Parse(":::video\n" + src + "\n:::\n"); err == nil {
				t.Errorf("Parse accepted invalid video source %q", src)
			}
		}
		if _, err := Serialize(model.Document{Blocks: []model.Block{{ID: "block-v", Type: model.BlockVideo, Src: src}}}); err == nil {
			t.Errorf("Serialize accepted invalid video source %q", src)
		}
		doc := model.Document{Blocks: []model.Block{{ID: "block-v", Type: model.BlockVideo, Src: src}}}
		if err := ValidateForPublish(doc); err == nil {
			t.Errorf("ValidateForPublish accepted invalid video source %q", src)
		}
	}
}

func TestParseVideoDirectiveAndStableIDRoundTrip(t *testing.T) {
	src := "<!-- block:block-video -->\n:::video\nhttps://player.vimeo.com/video/76979871\n:::\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].ID != "block-video" || doc.Blocks[0].Src != "https://player.vimeo.com/video/76979871" {
		t.Fatalf("parsed video = %#v", doc.Blocks)
	}
	clean, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	if clean != ":::video\nhttps://player.vimeo.com/video/76979871\n:::\n" {
		t.Fatalf("clean markdown = %q", clean)
	}
	reparsed, err := Parse(clean)
	if err != nil {
		t.Fatal(err)
	}
	hydrated := HydrateBlockIDs(reparsed, []model.BlockMeta{{ID: "block-video", Type: model.BlockVideo}})
	if err := ValidateForPublish(hydrated); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(BlockIDs(hydrated), []string{"block-video"}) {
		t.Fatalf("hydrated ids = %v", BlockIDs(hydrated))
	}
}

func TestRenderVideoEmbedHTML(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-yt", Type: model.BlockVideo, Src: "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"},
		{ID: "block-vimeo", Type: model.BlockVideo, Src: "https://player.vimeo.com/video/76979871"},
		{ID: "block-local", Type: model.BlockVideo, Src: "/assets/asset-video123456"},
	}}
	html, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(html)
	wantFragments := []string{
		`<div class="wiki-video wiki-video-embed" data-block-id="block-yt" data-provider="youtube">`,
		`<iframe src="https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ" title="YouTube video" loading="lazy" referrerpolicy="strict-origin-when-cross-origin" sandbox="allow-scripts allow-same-origin allow-presentation allow-popups" allowfullscreen></iframe>`,
		`<div class="wiki-video wiki-video-embed" data-block-id="block-vimeo" data-provider="vimeo">`,
		`<iframe src="https://player.vimeo.com/video/76979871" title="Vimeo video" loading="lazy" referrerpolicy="strict-origin-when-cross-origin" sandbox="allow-scripts allow-same-origin allow-presentation allow-popups" allowfullscreen></iframe>`,
		`<div class="wiki-video" data-block-id="block-local"><video controls preload="metadata" src="/assets/asset-video123456"></video></div>`,
	}
	for _, want := range wantFragments {
		if !strings.Contains(out, want) {
			t.Errorf("rendered video HTML missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "allow-top-navigation") {
		t.Errorf("iframe sandbox must not allow top navigation:\n%s", out)
	}
	if strings.Count(out, "<iframe") != 2 {
		t.Errorf("expected exactly 2 iframes, got %d:\n%s", strings.Count(out, "<iframe"), out)
	}
	if strings.Count(out, "<video") != 1 {
		t.Errorf("expected exactly 1 local video, got %d:\n%s", strings.Count(out, "<video"), out)
	}
}

func TestRenderVideoEmbedBlocksXSS(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: `block-" onload="alert(1)`, Type: model.BlockVideo, Src: `https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"><script>alert(1)</script>`},
		{ID: "block-srcdoc", Type: model.BlockVideo, Src: `https://player.vimeo.com/video/76979871" srcdoc="<script>alert(1)</script>`},
		{ID: "block-js", Type: model.BlockVideo, Src: "javascript:alert(1)"},
		{ID: "block-data", Type: model.BlockVideo, Src: "data:text/html,<iframe src=x>"},
		{ID: "block-http", Type: model.BlockVideo, Src: "http://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"},
		{ID: "block-query", Type: model.BlockVideo, Src: "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1"},
		{ID: "block-evil-host", Type: model.BlockVideo, Src: "https://evil.example/embed/dQw4w9WgXcQ"},
	}}
	html, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(html)
	lower := strings.ToLower(out)
	for _, bad := range []string{
		"<script", "<iframe", "srcdoc", "javascript:", "data:", "onload=", "onerror=",
		"allow-top-navigation", "http://www.youtube", "evil.example", "?autoplay",
	} {
		if strings.Contains(lower, bad) {
			t.Errorf("unsafe video render contains %q:\n%s", bad, out)
		}
	}
	if out != "" {
		t.Errorf("invalid video blocks should render nothing, got %q", out)
	}
}

func TestVideoSanitizedAttributesEscapeBlockID(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{{
		ID:   `block-x" onmouseover="alert(1)`,
		Type: model.BlockVideo,
		Src:  "https://player.vimeo.com/video/76979871",
	}}}
	rendered, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rendered)
	if strings.Contains(out, `onmouseover="alert(1)"`) {
		t.Errorf("unescaped attribute injection in render:\n%s", out)
	}
	if !strings.Contains(out, `data-block-id="block-x&#34; onmouseover=&#34;alert(1)"`) {
		t.Errorf("block id attribute was not escaped:\n%s", out)
	}
}
