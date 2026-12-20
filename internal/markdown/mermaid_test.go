package markdown

import (
	"reflect"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func TestRenderMermaidBlockContainerAndFallback(t *testing.T) {
	code := "graph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]\n"
	doc := model.Document{Blocks: []model.Block{{
		ID:       "block-mermaid-1",
		Type:     model.BlockCodeBlock,
		Language: "mermaid",
		Code:     code,
	}}}
	rendered, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rendered)
	wantFragments := []string{
		`<div class="mermaid-block" data-block-id="block-mermaid-1">`,
		`<pre class="mermaid-source"><code class="language-mermaid">graph TD`,
		`A[Start] --&gt; B{Decide}`,
		`B --&gt;|Yes| C[OK]`,
		`</code></pre>`,
		`<div class="mermaid-output" hidden></div>`,
		`</div>`,
	}
	for _, want := range wantFragments {
		if !strings.Contains(out, want) {
			t.Errorf("rendered mermaid HTML missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "<pre") != 1 {
		t.Errorf("expected exactly one fallback pre block:\n%s", out)
	}
	if strings.Contains(out, `<pre class="mermaid-source" hidden`) {
		t.Errorf("fallback source must be visible without JavaScript:\n%s", out)
	}
	if strings.Contains(out, "<svg") {
		t.Errorf("server render must not emit SVG for mermaid:\n%s", out)
	}
}

func TestRenderMermaidLanguageCaseInsensitive(t *testing.T) {
	for _, lang := range []string{"mermaid", "Mermaid", "MERMAID", "MerMaid"} {
		doc := model.Document{Blocks: []model.Block{{
			ID:       "block-case",
			Type:     model.BlockCodeBlock,
			Language: lang,
			Code:     "graph TD\n  A --> B\n",
		}}}
		rendered, err := Render(doc)
		if err != nil {
			t.Fatal(err)
		}
		out := string(rendered)
		if !strings.Contains(out, `class="mermaid-block"`) {
			t.Errorf("language %q was not rendered as a mermaid block:\n%s", lang, out)
		}
		if !strings.Contains(out, `class="language-mermaid"`) {
			t.Errorf("language %q fallback code class = wrong:\n%s", lang, out)
		}
	}
}

func TestRenderMermaidEscapesXSSSource(t *testing.T) {
	malicious := "</code><script>alert(1)</script>\n" +
		`<img src=x onerror="alert(2)">` + "\n" +
		"click A \"javascript:alert(3)\"\n" +
		"graph TD\n" +
		"  A[\"<b onmouseover=alert(4)>x</b>\"] --> B\n"
	doc := model.Document{Blocks: []model.Block{{
		ID:       `block-mermaid" onclick="alert(5)`,
		Type:     model.BlockCodeBlock,
		Language: "mermaid",
		Code:     malicious,
	}}}
	rendered, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rendered)
	lower := strings.ToLower(out)
	for _, bad := range []string{
		"<script", "<img", `<script>alert`, `onclick="alert(5)"`, `onerror="`,
		`<b onmouseover`, "<svg", "javascript:alert(5)",
	} {
		if strings.Contains(lower, bad) {
			t.Errorf("unsafe mermaid render contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "&lt;/code&gt;&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("malicious source was not HTML-escaped:\n%s", out)
	}
	if !strings.Contains(out, `data-block-id="block-mermaid&#34; onclick=&#34;alert(5)"`) {
		t.Errorf("block id attribute was not escaped:\n%s", out)
	}
}

func TestRenderNonMermaidCodeBlocksUnchanged(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{
		{ID: "block-go", Type: model.BlockCodeBlock, Language: "go", Code: "fmt.Println(\"hi\")"},
		{ID: "block-html", Type: model.BlockCodeBlock, Language: "html", Code: "<p>hello</p>"},
		{ID: "block-plain", Type: model.BlockCodeBlock, Language: "", Code: "plain"},
	}}
	rendered, err := Render(doc)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rendered)
	want := []string{
		`<pre data-block-id="block-go"><code class="language-go">fmt.Println(&#34;hi&#34;)</code></pre>`,
		`<pre data-block-id="block-html"><code class="language-html">&lt;p&gt;hello&lt;/p&gt;</code></pre>`,
		`<pre data-block-id="block-plain"><code>plain</code></pre>`,
	}
	for _, fragment := range want {
		if !strings.Contains(out, fragment) {
			t.Errorf("non-mermaid code output missing %q:\n%s", fragment, out)
		}
	}
	if strings.Contains(out, "mermaid-block") || strings.Contains(out, "mermaid-output") {
		t.Errorf("non-mermaid code blocks emitted mermaid container:\n%s", out)
	}
}

func TestMermaidValidateRoundTripAndBlockHash(t *testing.T) {
	src := "```mermaid\ngraph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]\n```\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Blocks) != 1 || doc.Blocks[0].Type != model.BlockCodeBlock || doc.Blocks[0].Language != "mermaid" {
		t.Fatalf("parsed blocks = %#v", doc.Blocks)
	}
	if !reflect.DeepEqual(doc.Blocks[0].Code, "graph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]") {
		t.Fatalf("parsed mermaid code = %q", doc.Blocks[0].Code)
	}
	hydrated := HydrateBlockIDs(doc, []model.BlockMeta{{ID: "block-mermaid", Type: model.BlockCodeBlock}})
	if err := ValidateForPublish(hydrated); err != nil {
		t.Fatalf("ValidateForPublish rejected mermaid block: %v", err)
	}
	if !reflect.DeepEqual(BlockIDs(hydrated), []string{"block-mermaid"}) {
		t.Fatalf("hydrated ids = %v", BlockIDs(hydrated))
	}
	out, err := Serialize(hydrated)
	if err != nil {
		t.Fatal(err)
	}
	if out != src {
		t.Fatalf("serialize mermaid = %q, want %q", out, src)
	}
	reparsed, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if reparsed.Blocks[0].Language != "mermaid" || reparsed.Blocks[0].Code != doc.Blocks[0].Code {
		t.Fatalf("reparsed mermaid differs: %#v", reparsed.Blocks[0])
	}

	base := model.Block{Type: model.BlockCodeBlock, Language: "mermaid", Code: "graph TD\nA-->B"}
	sameOtherID := base
	sameOtherID.ID = "block-other"
	if BlockHash(base) != BlockHash(sameOtherID) {
		t.Fatal("mermaid block hash should ignore block id")
	}
	changedCode := base
	changedCode.Code = "graph TD\nA-->C"
	if BlockHash(base) == BlockHash(changedCode) {
		t.Fatal("mermaid block hash should change with code")
	}
	changedLang := base
	changedLang.Language = "go"
	if BlockHash(base) == BlockHash(changedLang) {
		t.Fatal("mermaid block hash should change with language")
	}
	if !IsSubstantive(base) {
		t.Fatal("non-empty mermaid block should be substantive")
	}
	if IsSubstantive(model.Block{Type: model.BlockCodeBlock, Language: "mermaid", Code: "  \n"}) {
		t.Fatal("empty mermaid block should not be substantive")
	}
}

func TestMermaidValidateMissingIDRejected(t *testing.T) {
	doc := model.Document{Blocks: []model.Block{{Type: model.BlockCodeBlock, Language: "mermaid", Code: "graph TD\nA-->B"}}}
	if err := ValidateForPublish(doc); err == nil {
		t.Fatal("expected missing block id to be rejected")
	}
}
