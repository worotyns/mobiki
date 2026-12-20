package markdown

import (
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func TestTableParseRenderSerializeRoundTrip(t *testing.T) {
	src := "| Name | Count | Note |\n" +
		"| :--- | ---: | :---: |\n" +
		"| **Alpha** | 10 | a \\| b |\n" +
		"| [[warunki]] | 2 | [site](https://example.com) |\n" +
		"| missing |\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].Type != model.BlockTable {
		t.Fatalf("parsed blocks = %#v", doc.Blocks)
	}
	table := doc.Blocks[0]
	if len(table.Header) != 3 || len(table.Rows) != 3 {
		t.Fatalf("table shape header=%d rows=%d", len(table.Header), len(table.Rows))
	}
	if got := table.Align; len(got) != 3 || got[0] != "left" || got[1] != "right" || got[2] != "center" {
		t.Fatalf("alignments = %#v", got)
	}
	if len(table.Rows[2]) != 3 || len(table.Rows[2][1]) != 0 || len(table.Rows[2][2]) != 0 {
		t.Fatalf("missing cells were not padded: %#v", table.Rows[2])
	}
	// Escaped pipe is literal text, not a column separator; bold is preserved.
	if len(table.Rows[0]) != 3 {
		t.Fatalf("escaped pipe split row: %#v", table.Rows[0])
	}
	out, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a \\| b") {
		t.Fatalf("escaped pipe not canonicalized:\n%s", out)
	}
	reparsed, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := Serialize(reparsed)
	if err != nil {
		t.Fatal(err)
	}
	if out != out2 {
		t.Fatalf("unstable table round trip:\n%s\n---\n%s", out, out2)
	}
	if len(reparsed.Blocks) != 1 || reparsed.Blocks[0].Type != model.BlockTable {
		t.Fatalf("reparsed not a table: %#v", reparsed.Blocks)
	}

	hydrated := HydrateBlockIDs(doc, []model.BlockMeta{{ID: "block-table", Type: model.BlockTable}})
	if err := ValidateForPublish(hydrated); err != nil {
		t.Fatalf("valid table rejected: %v", err)
	}
	html, err := Render(hydrated)
	if err != nil {
		t.Fatal(err)
	}
	got := string(html)
	for _, want := range []string{
		`<div class="table-wrap" data-block-id="block-table"><table>`,
		`<thead>`,
		`<th class="align-left">Name</th>`,
		`<th class="align-right">Count</th>`,
		`<th class="align-center">Note</th>`,
		`<strong>Alpha</strong>`,
		`a | b`,
		`<a href="/warunki" data-wiki-link>warunki</a>`,
		`<a href="https://example.com" class="external-link" rel="noopener noreferrer">site</a>`,
		`</tbody>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered table missing %q:\n%s", want, got)
		}
	}
}

func TestTableWithoutOuterPipesAndAlignmentVariants(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "no outer pipes",
			src:  "A | B\n--- | ---\n1 | 2\n",
			want: []string{"", ""},
		},
		{
			name: "single column",
			src:  "| Only |\n| :---: |\n| cell |\n",
			want: []string{"center"},
		},
		{
			name: "extra cells ignored",
			src:  "| A | B |\n| --- | --- |\n| 1 | 2 | 3 |\n",
			want: []string{"", ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Parse(tc.src)
			if err != nil {
				t.Fatal(err)
			}
			if len(doc.Blocks) != 1 || doc.Blocks[0].Type != model.BlockTable {
				t.Fatalf("not parsed as table: %#v", doc.Blocks)
			}
			if len(doc.Blocks[0].Align) != len(tc.want) {
				t.Fatalf("align count = %d, want %d", len(doc.Blocks[0].Align), len(tc.want))
			}
			for i := range tc.want {
				if doc.Blocks[0].Align[i] != tc.want[i] {
					t.Errorf("align[%d] = %q, want %q", i, doc.Blocks[0].Align[i], tc.want[i])
				}
			}
			for _, row := range doc.Blocks[0].Rows {
				if len(row) != len(tc.want) {
					t.Errorf("row width = %d, want %d", len(row), len(tc.want))
				}
			}
		})
	}
}

func TestTableNotConfusedWithOtherMarkdown(t *testing.T) {
	for name, src := range map[string]string{
		"paragraph with pipe":           "a | b\n\nnext",
		"delimiter without header pipe": "a\n--- | ---\n",
		"mismatched delimiter":          "| A | B |\n| --- |\n",
		"fenced code":                   "```\n| A | B |\n| --- | --- |\n| 1 | 2 |\n```\n",
		"horizontal rule":               "---\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := Parse(src)
			if err != nil {
				t.Fatal(err)
			}
			for _, block := range doc.Blocks {
				if block.Type == model.BlockTable {
					t.Fatalf("%s must not become a table: %#v", name, block)
				}
			}
		})
	}
	doc, err := Parse("```\n| A | B |\n| --- | --- |\n```\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].Type != model.BlockCodeBlock {
		t.Fatalf("fenced table parsed as %#v", doc.Blocks)
	}
}

func TestTableEscapesHTMLAndRejectsUnsafePublish(t *testing.T) {
	src := "| <script>x</script> | A |\n| --- | --- |\n| <img src=x onerror=alert(1)> | [bad](javascript:alert(1)) |\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	doc = HydrateBlockIDs(doc, []model.BlockMeta{{ID: "block-t", Type: model.BlockTable}})
	if err := ValidateForPublish(doc); err == nil {
		t.Fatal("unsafe javascript link inside table should fail validation")
	}
	html, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	got := string(html)
	if strings.Contains(got, "<script") || strings.Contains(got, "<img") || strings.Contains(got, "javascript:") {
		t.Fatalf("unsafe table HTML: %s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;x&lt;/script&gt;") || !strings.Contains(got, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Fatalf("table cells not escaped: %s", got)
	}
}

func TestTableValidationAndBlockHelpers(t *testing.T) {
	if !IsSubstantive(model.Block{Type: model.BlockTable, Header: [][]model.Inline{{{Kind: model.InlineText, Text: "x"}}}}) {
		t.Fatal("non-empty table should be substantive")
	}
	if IsSubstantive(model.Block{Type: model.BlockTable, Header: [][]model.Inline{{}}}) {
		t.Fatal("empty table should not be substantive")
	}
	valid := model.Block{
		ID:     "block-t",
		Type:   model.BlockTable,
		Header: [][]model.Inline{{{Kind: model.InlineText, Text: "A"}}},
		Rows:   [][][]model.Inline{{{{Kind: model.InlineText, Text: "1"}}}},
		Align:  []string{"left"},
	}
	if BlockHash(valid) != BlockHash(model.Block{Type: model.BlockTable, Header: valid.Header, Rows: valid.Rows, Align: valid.Align}) {
		t.Fatal("table hash should ignore ID")
	}
	changed := valid
	changed.Rows = [][][]model.Inline{{{{Kind: model.InlineText, Text: "2"}}}}
	if BlockHash(valid) == BlockHash(changed) {
		t.Fatal("table hash should change with content")
	}
	invalidCases := []model.Block{
		{Type: model.BlockTable},
		{Type: model.BlockTable, Header: valid.Header, Rows: [][][]model.Inline{{}}},
		{Type: model.BlockTable, Header: valid.Header, Align: []string{"justify"}},
		{Type: model.BlockTable, Header: valid.Header, Align: []string{"left", "right"}},
		{Type: model.BlockTable, Header: valid.Header, Rows: [][][]model.Inline{{{{Kind: model.InlineText, Text: "a\nb"}}}}},
		{Type: model.BlockTable, Header: valid.Header, Rows: [][][]model.Inline{{{{Kind: model.InlineLink, Text: "bad", Href: "javascript:alert(1)"}}}}},
	}
	for i, block := range invalidCases {
		if _, err := Serialize(model.Document{Blocks: []model.Block{block}}); err == nil {
			t.Errorf("invalid table case %d serialized without error", i)
		}
	}
	links := OutgoingLinks(model.Document{Blocks: []model.Block{{
		Type:   model.BlockTable,
		Header: [][]model.Inline{{{Kind: model.InlineWikiLink, Target: "warunki"}}},
		Rows:   [][][]model.Inline{{{{Kind: model.InlineWikiLink, Target: "lokale/knajpy"}}}},
	}}})
	if strings.Join(links, ",") != "lokale/knajpy,warunki" {
		t.Fatalf("table outgoing links = %#v", links)
	}
	// A paragraph that would look like a table when serialized must stay text.
	doc := model.Document{Blocks: []model.Block{{Type: model.BlockParagraph, Inlines: []model.Inline{
		{Kind: model.InlineText, Text: "A | B\n--- | ---"},
	}}}}
	out, err := Serialize(doc)
	if err != nil {
		t.Fatal(err)
	}
	reparsed, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(reparsed.Blocks) != 1 || reparsed.Blocks[0].Type != model.BlockParagraph {
		t.Fatalf("serialized paragraph turned into table: %q -> %#v", out, reparsed.Blocks)
	}
}
