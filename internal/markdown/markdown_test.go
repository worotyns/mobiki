package markdown

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func TestRoundTripFixtures(t *testing.T) {
	data, err := os.ReadFile("testdata/roundtrip.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name     string `json:"name"`
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixtures {
		t.Run(tc.Name, func(t *testing.T) {
			doc, err := Parse(tc.Markdown)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if err := ValidateForPublish(doc); err != nil {
				t.Fatalf("validate: %v", err)
			}
			got, err := Serialize(doc)
			if err != nil {
				t.Fatalf("serialize: %v", err)
			}
			if got != tc.Markdown {
				t.Fatalf("serialize mismatch:\n--- want ---\n%s\n--- got ---\n%s", tc.Markdown, got)
			}
			doc2, err := Parse(got)
			if err != nil {
				t.Fatalf("reparse: %v", err)
			}
			if !reflect.DeepEqual(doc, doc2) {
				t.Fatalf("round-trip parse mismatch:\n%#v\n%#v", doc, doc2)
			}
		})
	}
}

func TestSerializeParseDocumentRoundTrip(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-a1", Type: model.BlockHeading, Level: 2, Inlines: []model.Inline{{Kind: model.InlineText, Text: "Heading"}}},
		{ID: "block-a2", Type: model.BlockParagraph, Inlines: []model.Inline{
			{Kind: model.InlineText, Text: "bold", Bold: true},
			{Kind: model.InlineText, Text: " and "},
			{Kind: model.InlineLink, Text: "link", Href: "https://example.com/x(1)", Italic: true},
			{Kind: model.InlineText, Text: " and "},
			{Kind: model.InlineWikiLink, Target: "topics/example"},
		}},
		{ID: "block-a3", Type: model.BlockCodeBlock, Language: "go", Code: "fmt.Println(\"```\")\n"},
		{ID: "block-a4", Type: model.BlockImage, Src: "/assets/asset-abcdef123456", Alt: "alt [x]"},
		{ID: "block-a5", Type: model.BlockOrderedList, Items: [][]model.Inline{
			{{Kind: model.InlineText, Text: "one"}},
			{{Kind: model.InlineText, Text: "two"}},
		}},
	}}
	md, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(md)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateForPublish(parsed); err != nil {
		t.Fatal(err)
	}
	md2, err := Serialize(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if md != md2 {
		t.Fatalf("unstable serialization:\n%s\n---\n%s", md, md2)
	}
	if len(parsed.Blocks) != len(doc.Blocks) {
		t.Fatalf("block count %d != %d", len(parsed.Blocks), len(doc.Blocks))
	}
	if parsed.Blocks[2].Code != doc.Blocks[2].Code {
		t.Fatalf("code roundtrip mismatch: %q", parsed.Blocks[2].Code)
	}
}

func TestParsePlainMarkdownWithoutMarkers(t *testing.T) {
	src := "# Title\n\nA paragraph with [[other-page]] and [x](/other-page).\n\n- a\n- b\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Blocks) != 3 {
		t.Fatalf("expected 3 blocks, got %d", len(doc.Blocks))
	}
	if doc.Blocks[0].Type != model.BlockHeading || doc.Blocks[0].ID != "" {
		t.Fatalf("unexpected heading: %#v", doc.Blocks[0])
	}
	if err := ValidateForPublish(doc); err == nil {
		t.Fatal("expected validation to reject missing block ids")
	}
}

func TestValidateForPublishRejectsUnsafeContent(t *testing.T) {
	cases := []model.Document{
		{Blocks: []model.Block{{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineLink, Text: "x", Href: "javascript:alert(1)"}}}}},
		{Blocks: []model.Block{{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineWikiLink, Target: "../etc"}}}}},
		{Blocks: []model.Block{{ID: "block-1", Type: model.BlockImage, Src: "https://evil.example/x.png"}}},
		{Blocks: []model.Block{{ID: "block-1", Type: model.BlockParagraph}, {ID: "block-1", Type: model.BlockParagraph}}},
		{Blocks: []model.Block{{ID: "block-1", Type: model.BlockHeading, Level: 4}}},
	}
	for i, doc := range cases {
		if err := ValidateForPublish(doc); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestRenderEscapesUserContentAndBlocksUnsafeURLs(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{
			{Kind: model.InlineText, Text: `<script>alert("x")</script>`},
			{Kind: model.InlineLink, Text: `click`, Href: `javascript:alert(1)`},
			{Kind: model.InlineLink, Text: `ok`, Href: `https://example.com/" onmouseover="x`},
		}},
		{ID: "block-2", Type: model.BlockImage, Src: `/assets/asset-abcdef123456" onerror="x`, Alt: `"><img src=x onerror=alert(1)>`},
		{ID: "block-3", Type: model.BlockCodeBlock, Language: "js", Code: `<script>alert(1)</script>`},
		{ID: "block-4", Type: model.BlockVideo, Src: "javascript:alert(1)"},
	}}
	html, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(html)
	for _, bad := range []string{"<script>", "javascript:", "<img", "onmouseover=\"", "<video"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("unsafe output contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Errorf("expected escaped script text in output: %s", out)
	}
	// The "ok" link has an invalid URL (space/quote) and must render as plain text, escaped.
	if strings.Contains(out, `href="https://example.com/&#34; onmouseover=`) {
		t.Errorf("unsafe link attribute was rendered: %s", out)
	}
}

func TestOutgoingLinksAndAssets(t *testing.T) {
	src := "<!-- block:block-1 -->\nSee [[topics/example]] and [x](/getting-started) and [asset](/assets/asset-abcdef123456) and [bad](/recent).\n\n<!-- block:block-2 -->\n![img](/assets/asset-abcdef123456)\n\n<!-- block:block-3 -->\n:::video\n/assets/asset-video123456\n:::\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	gotLinks := OutgoingLinks(doc)
	wantLinks := []string{"getting-started", "topics/example"}
	if !reflect.DeepEqual(gotLinks, wantLinks) {
		t.Fatalf("outgoing links = %v, want %v", gotLinks, wantLinks)
	}
	gotAssets := AssetIDs(doc)
	wantAssets := []string{"asset-abcdef123456", "asset-video123456"}
	if !reflect.DeepEqual(gotAssets, wantAssets) {
		t.Fatalf("assets = %v, want %v", gotAssets, wantAssets)
	}
}

func TestBlockHashAndSubstantive(t *testing.T) {
	a := model.Block{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "hello"}}}
	b := model.Block{ID: "block-2", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "hello"}}}
	c := model.Block{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "hello!"}}}
	if BlockHash(a) != BlockHash(b) {
		t.Fatal("hash should ignore block id")
	}
	if BlockHash(a) == BlockHash(c) {
		t.Fatal("hash should change with content")
	}
	if IsSubstantive(model.Block{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "  "}}}) {
		t.Fatal("whitespace paragraph should be trivial")
	}
	if !IsSubstantive(a) {
		t.Fatal("non-empty paragraph should be substantive")
	}
	if !IsSubstantive(model.Block{Type: model.BlockHorizontalRule}) {
		t.Fatal("horizontal rule should be substantive")
	}
}

func TestValidateLinkURL(t *testing.T) {
	good := []string{"https://example.com", "http://localhost:8080/a?b=c#d", "mailto:a@example.com", "/getting-started", "/topics/example?x=1"}
	bad := []string{"javascript:alert(1)", "data:text/html,x", "//evil.example/x", "relative/path", "https://example.com/a b", "/foo/../bar", "vbscript:x", ""}
	for _, u := range good {
		if !ValidateLinkURL(u) {
			t.Errorf("expected safe: %q", u)
		}
	}
	for _, u := range bad {
		if ValidateLinkURL(u) {
			t.Errorf("expected unsafe: %q", u)
		}
	}
}
