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
			hydrated := HydrateBlockIDs(doc, nil)
			if err := ValidateForPublish(hydrated); err != nil {
				t.Fatalf("validate: %v", err)
			}
			got, err := Serialize(doc)
			if err != nil {
				t.Fatalf("serialize: %v", err)
			}
			if strings.Contains(got, "<!-- block:") {
				t.Fatalf("serialized output contains legacy marker:\n%s", got)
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

func TestLegacyMarkersStillParseAndSerializeClean(t *testing.T) {
	legacy := "<!-- block:block-001 -->\n# Title\n\n<!-- block:block-002 -->\nBody **text**\n\n<!-- block:block-003 -->\n"
	doc, err := Parse(legacy)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"block-001", "block-002", "block-003"}
	if !reflect.DeepEqual(BlockIDs(doc), wantIDs) {
		t.Fatalf("legacy ids = %v, want %v", BlockIDs(doc), wantIDs)
	}
	if len(doc.Blocks) != 3 || doc.Blocks[2].Type != model.BlockParagraph || len(doc.Blocks[2].Inlines) != 0 {
		t.Fatalf("legacy empty paragraph not preserved: %#v", doc.Blocks)
	}
	clean, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(clean, "<!--") {
		t.Fatalf("clean output contains HTML marker: %q", clean)
	}
	wantClean := "# Title\n\nBody **text**\n\n\\\n"
	if clean != wantClean {
		t.Fatalf("clean markdown = %q, want %q", clean, wantClean)
	}
	parsed, err := Parse(clean)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(BlockIDs(parsed), []string{"", "", ""}) {
		t.Fatalf("clean parse ids = %v", BlockIDs(parsed))
	}
	metas := []model.BlockMeta{
		{ID: "block-001", Type: model.BlockHeading},
		{ID: "block-002", Type: model.BlockParagraph},
		{ID: "block-003", Type: model.BlockParagraph},
	}
	hydrated := HydrateBlockIDs(parsed, metas)
	if !reflect.DeepEqual(BlockIDs(hydrated), wantIDs) {
		t.Fatalf("hydrated ids = %v, want %v", BlockIDs(hydrated), wantIDs)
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
	if strings.Contains(md, "<!-- block:") {
		t.Fatalf("serialization emitted block marker:\n%s", md)
	}
	parsed, err := Parse(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Blocks) != len(doc.Blocks) {
		t.Fatalf("block count %d != %d", len(parsed.Blocks), len(doc.Blocks))
	}
	parsed = HydrateBlockIDs(parsed, blockMetasForDoc(doc))
	if err := ValidateForPublish(parsed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(BlockIDs(parsed), BlockIDs(doc)) {
		t.Fatalf("hydrated ids = %v, want %v", BlockIDs(parsed), BlockIDs(doc))
	}
	md2, err := Serialize(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if md != md2 {
		t.Fatalf("unstable serialization:\n%s\n---\n%s", md, md2)
	}
	if !reflect.DeepEqual(parsed.Blocks, doc.Blocks) {
		t.Fatalf("parsed blocks differ:\n%#v\n%#v", parsed.Blocks, doc.Blocks)
	}
}

func blockMetasForDoc(doc model.Document) []model.BlockMeta {
	out := make([]model.BlockMeta, 0, len(doc.Blocks))
	for _, b := range doc.Blocks {
		out = append(out, model.BlockMeta{ID: b.ID, Type: b.Type})
	}
	return out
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

func TestEmptyParagraphRoundTrip(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "before"}}},
		{ID: "block-2", Type: model.BlockParagraph},
		{ID: "block-3", Type: model.BlockParagraph},
		{ID: "block-4", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "after"}}},
	}}
	md, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(md, "<!--") {
		t.Fatalf("empty paragraph emitted marker: %q", md)
	}
	want := "before\n\n\\\n\n\\\n\nafter\n"
	if md != want {
		t.Fatalf("serialize = %q, want %q", md, want)
	}
	parsed, err := Parse(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Blocks) != 4 || parsed.Blocks[1].Type != model.BlockParagraph || len(parsed.Blocks[1].Inlines) != 0 {
		t.Fatalf("parsed empty paragraphs = %#v", parsed.Blocks)
	}
	out, err := Serialize(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if out != md {
		t.Fatalf("unstable empty paragraph round trip:\n%q\n%q", md, out)
	}

	// A literal backslash paragraph is still distinct from an empty paragraph.
	bsDoc := model.Document{Blocks: []model.Block{{ID: "block-1", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "\\"}}}}}
	bsMD, err := Serialize(bsDoc)
	if err != nil {
		t.Fatal(err)
	}
	if bsMD == "\\\n" {
		t.Fatalf("literal backslash collided with empty paragraph sentinel")
	}
	bsParsed, err := Parse(bsMD)
	if err != nil {
		t.Fatal(err)
	}
	if len(bsParsed.Blocks[0].Inlines) != 1 || bsParsed.Blocks[0].Inlines[0].Text != "\\" {
		t.Fatalf("literal backslash parsed as %#v", bsParsed.Blocks[0].Inlines)
	}
}

func TestHydrateBlockIDs(t *testing.T) {
	metas := []model.BlockMeta{
		{ID: "block-a", Type: model.BlockParagraph},
		{ID: "block-b", Type: model.BlockHeading},
		{ID: "block-c", Type: model.BlockParagraph},
	}
	t.Run("matching list", func(t *testing.T) {
		doc := model.Document{Blocks: []model.Block{
			{Type: model.BlockParagraph},
			{Type: model.BlockHeading},
			{Type: model.BlockParagraph},
		}}
		got := HydrateBlockIDs(doc, metas)
		if !reflect.DeepEqual(BlockIDs(got), []string{"block-a", "block-b", "block-c"}) {
			t.Fatalf("ids = %v", BlockIDs(got))
		}
		if doc.Blocks[0].ID != "" {
			t.Fatal("HydrateBlockIDs mutated input document")
		}
	})
	t.Run("type change gets deterministic ext id", func(t *testing.T) {
		doc := model.Document{Blocks: []model.Block{
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "one"}}},
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "changed"}}},
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "three"}}},
		}}
		got := HydrateBlockIDs(doc, metas)
		ids := BlockIDs(got)
		if ids[0] != "block-a" || ids[2] != "block-c" {
			t.Fatalf("expected matching blocks to keep ids, got %v", ids)
		}
		if !strings.HasPrefix(ids[1], "block-ext-") {
			t.Fatalf("type-changed block id = %q, want block-ext-*", ids[1])
		}
		again := HydrateBlockIDs(doc, metas)
		if !reflect.DeepEqual(BlockIDs(again), ids) {
			t.Fatalf("fallback id not deterministic: %v vs %v", ids, BlockIDs(again))
		}
	})
	t.Run("no metadata block-ext deterministic and unique", func(t *testing.T) {
		doc := model.Document{Blocks: []model.Block{
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "same"}}},
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "same"}}},
		}}
		got1 := HydrateBlockIDs(doc, nil)
		got2 := HydrateBlockIDs(doc, nil)
		ids1, ids2 := BlockIDs(got1), BlockIDs(got2)
		if !reflect.DeepEqual(ids1, ids2) {
			t.Fatalf("not deterministic: %v vs %v", ids1, ids2)
		}
		if ids1[0] == ids1[1] {
			t.Fatalf("duplicate fallback ids: %v", ids1)
		}
		for _, id := range ids1 {
			if !strings.HasPrefix(id, "block-ext-") {
				t.Fatalf("id = %q, want block-ext-*", id)
			}
			if err := ValidateBlockIDs([]string{id}); err != nil {
				t.Fatalf("invalid fallback id %q: %v", id, err)
			}
		}
	})
	t.Run("manual add and remove", func(t *testing.T) {
		// Added heading between paragraph and paragraph: non-matching new block
		// gets an ext id, later matching types keep their metadata IDs.
		addDoc := model.Document{Blocks: []model.Block{
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "one"}}},
			{Type: model.BlockHeading, Inlines: []model.Inline{{Kind: model.InlineText, Text: "new"}}},
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "two"}}},
		}}
		addMetas := []model.BlockMeta{
			{ID: "block-one", Type: model.BlockParagraph},
			{ID: "block-two", Type: model.BlockParagraph},
		}
		gotAdd := BlockIDs(HydrateBlockIDs(addDoc, addMetas))
		if gotAdd[0] != "block-one" || !strings.HasPrefix(gotAdd[1], "block-ext-") || gotAdd[2] != "block-two" {
			t.Fatalf("manual add ids = %v", gotAdd)
		}
		// Removed heading: preceding paragraph and trailing paragraph-meta keep IDs.
		removeDoc := model.Document{Blocks: []model.Block{
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "one"}}},
			{Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "two"}}},
		}}
		gotRemove := BlockIDs(HydrateBlockIDs(removeDoc, metas))
		if gotRemove[0] != "block-a" || gotRemove[1] != "block-c" {
			t.Fatalf("manual remove ids = %v", gotRemove)
		}
	})
	t.Run("preserves legacy marker ids and ignores invalid metadata ids", func(t *testing.T) {
		doc := model.Document{Blocks: []model.Block{
			{ID: "block-legacy", Type: model.BlockParagraph},
			{Type: model.BlockHeading},
		}}
		got := BlockIDs(HydrateBlockIDs(doc, []model.BlockMeta{
			{ID: "bad id", Type: model.BlockParagraph},
			{ID: "block-h", Type: model.BlockHeading},
		}))
		if got[0] != "block-legacy" || got[1] != "block-h" {
			t.Fatalf("ids = %v", got)
		}
	})
}

func TestApplyAndValidateBlockIDs(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-old", Type: model.BlockParagraph},
		{Type: model.BlockParagraph},
	}}
	got, err := ApplyBlockIDs(doc, []string{"block-new-1", "block-new-2"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(BlockIDs(got), []string{"block-new-1", "block-new-2"}) {
		t.Fatalf("ids = %v", BlockIDs(got))
	}
	if doc.Blocks[0].ID != "block-old" {
		t.Fatal("ApplyBlockIDs mutated input")
	}
	if _, err := ApplyBlockIDs(doc, []string{"block-1"}); err == nil {
		t.Fatal("expected length mismatch error")
	}
	if _, err := ApplyBlockIDs(doc, []string{"block-1", "block-1"}); err == nil {
		t.Fatal("expected duplicate error")
	}
	if _, err := ApplyBlockIDs(doc, []string{"block-1", "not-a-block"}); err == nil {
		t.Fatal("expected format error")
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

func TestRenderMarksOnlyExternalLinksWithClass(t *testing.T) {
	src := "[external](https://example.com/a?b=1&c=2) [plain](http://example.org) [local](/getting-started) [mail](mailto:a@example.com) [unsafe](javascript:alert(1))\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rendered)
	want := []string{
		`<a href="https://example.com/a?b=1&amp;c=2" class="external-link" rel="noopener noreferrer">external</a>`,
		`<a href="http://example.org" class="external-link" rel="noopener noreferrer">plain</a>`,
		`<a href="/getting-started">local</a>`,
		`<a href="mailto:a@example.com">mail</a>`,
	}
	for _, fragment := range want {
		if !strings.Contains(out, fragment) {
			t.Errorf("rendered output missing %q:\n%s", fragment, out)
		}
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Errorf("unsafe link rendered as anchor:\n%s", out)
	}
	if strings.Count(out, "external-link") != 2 {
		t.Errorf("expected exactly 2 external-link classes:\n%s", out)
	}
	if strings.Count(out, `rel="noopener noreferrer"`) != 2 {
		t.Errorf("expected rel only on external links:\n%s", out)
	}
	// Rendering must not leak the presentation class into stored Markdown.
	md, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	if md != src {
		t.Errorf("serialize after render changed markdown:\n%s", md)
	}
	if strings.Contains(md, "external-link") {
		t.Errorf("markdown contains render-only class:\n%s", md)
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
