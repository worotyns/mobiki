package markdown

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strings"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

var assetPathRe = regexp.MustCompile(`^/assets/(asset-[a-z0-9]{6,32})$`)

// ValidateLinkURL reports whether raw is a safe link destination: http(s), mailto,
// or an absolute local path starting with a single '/'. Dangerous schemes,
// protocol-relative URLs and control characters are rejected.
func ValidateLinkURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "\x00\r\n\t") {
		return false
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\ ") {
			return false
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "" || u.Host != "" {
			return false
		}
		for _, seg := range strings.Split(u.Path, "/") {
			if seg == ".." || seg == "." {
				return false
			}
		}
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" && u.Scheme != "mailto" {
		// mailto URLs have Opaque or Path instead of Host.
		if err != nil || u.Scheme != "mailto" {
			return false
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != "" && !strings.ContainsAny(raw, "\\ ")
	case "mailto":
		return (u.Opaque != "" || u.Path != "") && !strings.ContainsAny(raw, "\\ ")
	default:
		return false
	}
}

// ValidateForPublish validates a document before it becomes a published revision:
// all blocks must have valid unique IDs, supported types and safe links/assets.
func ValidateForPublish(doc model.Document) error {
	seen := make(map[string]struct{}, len(doc.Blocks))
	for i, block := range doc.Blocks {
		if block.ID == "" {
			return fmt.Errorf("block %d is missing an id", i)
		}
		if err := fsutil.ValidateBlockID(block.ID); err != nil {
			return fmt.Errorf("block %d: %w", i, err)
		}
		if _, dup := seen[block.ID]; dup {
			return fmt.Errorf("duplicate block id %q", block.ID)
		}
		seen[block.ID] = struct{}{}
		switch block.Type {
		case model.BlockParagraph, model.BlockBlockquote:
			if err := validateInlines(block.Inlines); err != nil {
				return fmt.Errorf("block %s: %w", block.ID, err)
			}
		case model.BlockHeading:
			if block.Level < 1 || block.Level > 3 {
				return fmt.Errorf("block %s: unsupported heading level %d", block.ID, block.Level)
			}
			if err := validateInlines(block.Inlines); err != nil {
				return fmt.Errorf("block %s: %w", block.ID, err)
			}
			for _, in := range block.Inlines {
				if strings.ContainsAny(in.Text+in.Target+in.Href, "\r\n") {
					return fmt.Errorf("block %s: inline content cannot contain a newline", block.ID)
				}
			}
		case model.BlockBulletList, model.BlockOrderedList:
			for _, item := range block.Items {
				if err := validateInlines(item); err != nil {
					return fmt.Errorf("block %s: %w", block.ID, err)
				}
				for _, in := range item {
					if strings.ContainsAny(in.Text+in.Target+in.Href, "\r\n") {
						return fmt.Errorf("block %s: list item cannot contain a newline", block.ID)
					}
				}
			}
		case model.BlockCodeBlock:
			if !langRe.MatchString(block.Language) {
				return fmt.Errorf("block %s: invalid language %q", block.ID, block.Language)
			}
		case model.BlockHorizontalRule:
		case model.BlockImage:
			if _, err := AssetIDFromURL(block.Src); err != nil {
				return fmt.Errorf("block %s: %w", block.ID, err)
			}
			if strings.ContainsAny(block.Alt, "\r\n") {
				return fmt.Errorf("block %s: image alt cannot contain a newline", block.ID)
			}
		case model.BlockVideo:
			if !ValidateVideoSrc(block.Src) {
				return fmt.Errorf("block %s: invalid video source %q", block.ID, block.Src)
			}
		case model.BlockTable:
			if err := validateTableBlock(block); err != nil {
				return fmt.Errorf("block %s: %w", block.ID, err)
			}
		default:
			return fmt.Errorf("block %s: unsupported type %q", block.ID, block.Type)
		}
	}
	return nil
}

func validateInlines(inlines []model.Inline) error {
	for _, in := range inlines {
		switch in.Kind {
		case model.InlineText:
		case model.InlineLink:
			if !ValidateLinkURL(in.Href) {
				return fmt.Errorf("unsafe or invalid link %q", in.Href)
			}
		case model.InlineWikiLink:
			if target, err := fsutil.NormalizePagePath(in.Target); err != nil || target != in.Target {
				return fmt.Errorf("invalid wiki link target %q", in.Target)
			}
		default:
			return fmt.Errorf("unsupported inline kind %q", in.Kind)
		}
	}
	return nil
}

// AssetIDFromURL extracts the asset id from an allowed /assets/<id> URL.
func AssetIDFromURL(src string) (string, error) {
	m := assetPathRe.FindStringSubmatch(src)
	if m == nil {
		return "", fmt.Errorf("invalid asset url %q", src)
	}
	return m[1], nil
}

// Render renders a parsed document to safe HTML. It never emits raw user HTML or
// executes content: text and attributes are escaped and unsafe URLs are discarded.
func Render(doc model.Document) (template.HTML, error) {
	var b strings.Builder
	for _, block := range doc.Blocks {
		idAttr := ""
		if block.ID != "" {
			idAttr = ` data-block-id="` + html.EscapeString(block.ID) + `"`
		}
		switch block.Type {
		case model.BlockParagraph:
			inline, err := renderInlines(block.Inlines)
			if err != nil {
				return "", err
			}
			b.WriteString("<p" + idAttr + ">" + inline + "</p>\n")
		case model.BlockHeading:
			if block.Level < 1 || block.Level > 3 {
				return "", fmt.Errorf("unsupported heading level %d", block.Level)
			}
			inline, err := renderInlines(block.Inlines)
			if err != nil {
				return "", err
			}
			tag := fmt.Sprintf("h%d", block.Level)
			b.WriteString("<" + tag + idAttr + ">" + inline + "</" + tag + ">\n")
		case model.BlockBulletList, model.BlockOrderedList:
			tag := "ul"
			if block.Type == model.BlockOrderedList {
				tag = "ol"
			}
			b.WriteString("<" + tag + idAttr + ">\n")
			for _, item := range block.Items {
				inline, err := renderInlines(item)
				if err != nil {
					return "", err
				}
				b.WriteString("<li>" + inline + "</li>\n")
			}
			b.WriteString("</" + tag + ">\n")
		case model.BlockBlockquote:
			inline, err := renderInlines(block.Inlines)
			if err != nil {
				return "", err
			}
			b.WriteString("<blockquote" + idAttr + "><p>" + inline + "</p></blockquote>\n")
		case model.BlockCodeBlock:
			if isMermaidLanguage(block.Language) {
				// Mermaid blocks keep their source escaped and visible as a
				// no-JS fallback; app.js lazy-loads the renderer only when such
				// blocks are present and replaces the source with SVG.
				b.WriteString(`<div class="mermaid-block"` + idAttr + `>` + "\n")
				b.WriteString(`<pre class="mermaid-source"><code class="language-mermaid">` + html.EscapeString(block.Code) + `</code></pre>` + "\n")
				b.WriteString(`<div class="mermaid-output" hidden></div>` + "\n")
				b.WriteString("</div>\n")
				break
			}
			class := ""
			if block.Language != "" && langRe.MatchString(block.Language) {
				class = ` class="language-` + html.EscapeString(block.Language) + `"`
			}
			b.WriteString("<pre" + idAttr + "><code" + class + ">" + html.EscapeString(block.Code) + "</code></pre>\n")
		case model.BlockHorizontalRule:
			b.WriteString("<hr" + idAttr + ">\n")
		case model.BlockImage:
			alt := html.EscapeString(block.Alt)
			if src, err := safeAssetSrc(block.Src); err == nil {
				b.WriteString(`<figure class="wiki-image"` + idAttr + `><img src="` + src + `" alt="` + alt + `" loading="lazy"></figure>` + "\n")
			} else {
				b.WriteString(`<p` + idAttr + `>` + alt + `</p>` + "\n")
			}
		case model.BlockVideo:
			info, err := ParseVideoSource(block.Src)
			if err != nil {
				break
			}
			switch info.Provider {
			case "asset":
				b.WriteString(`<div class="wiki-video"` + idAttr + `><video controls preload="metadata" src="` + html.EscapeString(info.Src) + `"></video></div>` + "\n")
			case "youtube", "vimeo":
				title := "YouTube video"
				if info.Provider == "vimeo" {
					title = "Vimeo video"
				}
				b.WriteString(`<div class="wiki-video wiki-video-embed"` + idAttr + ` data-provider="` + info.Provider + `"><iframe src="` + html.EscapeString(info.Src) + `" title="` + title + `" loading="lazy" referrerpolicy="strict-origin-when-cross-origin" sandbox="` + videoEmbedSandbox + `" allowfullscreen></iframe></div>` + "\n")
			}
		case model.BlockTable:
			b.WriteString(`<div class="table-wrap"` + idAttr + `><table>` + "\n")
			writeTableRow := func(tag string, cells [][]model.Inline) error {
				b.WriteString("<tr>")
				for col, cell := range cells {
					inline, err := renderInlines(cell)
					if err != nil {
						return err
					}
					class := ""
					if align := tableCellAlign(block.Align, col); align != "" {
						class = ` class="align-` + align + `"`
					}
					b.WriteString("<" + tag + class + ">" + inline + "</" + tag + ">")
				}
				b.WriteString("</tr>\n")
				return nil
			}
			b.WriteString("<thead>\n")
			if err := writeTableRow("th", block.Header); err != nil {
				return "", err
			}
			b.WriteString("</thead>\n")
			if len(block.Rows) > 0 {
				b.WriteString("<tbody>\n")
				for _, row := range block.Rows {
					if err := writeTableRow("td", row); err != nil {
						return "", err
					}
				}
				b.WriteString("</tbody>\n")
			}
			b.WriteString("</table></div>\n")
		default:
			return "", fmt.Errorf("unsupported block type %q", block.Type)
		}
	}
	return template.HTML(b.String()), nil
}

// isMermaidLanguage reports whether a code block language selects the Mermaid
// diagram renderer. Matching is case-insensitive; the stored language keeps its
// original spelling for lossless serialization.
func isMermaidLanguage(lang string) bool {
	return strings.EqualFold(lang, "mermaid")
}

func safeAssetSrc(src string) (string, error) {
	id, err := AssetIDFromURL(src)
	if err != nil {
		return "", err
	}
	if err := fsutil.ValidateAssetID(id); err != nil {
		return "", err
	}
	return "/assets/" + id, nil
}

// isExternalLinkURL reports whether a validated link leaves the wiki. It is
// render-only: stored Markdown never encodes this class.
func isExternalLinkURL(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func renderInlines(inlines []model.Inline) (string, error) {
	var b strings.Builder
	for _, in := range inlines {
		var inner string
		switch in.Kind {
		case model.InlineText, "":
			inner = html.EscapeString(in.Text)
		case model.InlineLink:
			label := html.EscapeString(in.Text)
			if ValidateLinkURL(in.Href) {
				inner = `<a href="` + html.EscapeString(in.Href) + `"`
				if isExternalLinkURL(in.Href) {
					inner += ` class="external-link" rel="noopener noreferrer"`
				}
				inner += `>` + label + `</a>`
			} else {
				inner = label
			}
		case model.InlineWikiLink:
			target, err := fsutil.NormalizePagePath(in.Target)
			if err != nil {
				inner = html.EscapeString(in.Target)
			} else {
				inner = `<a href="/` + html.EscapeString(target) + `" data-wiki-link>` + html.EscapeString(target) + `</a>`
			}
		default:
			return "", fmt.Errorf("unsupported inline kind %q", in.Kind)
		}
		if in.Bold && in.Italic {
			inner = "<strong><em>" + inner + "</em></strong>"
		} else if in.Bold {
			inner = "<strong>" + inner + "</strong>"
		} else if in.Italic {
			inner = "<em>" + inner + "</em>"
		}
		b.WriteString(inner)
	}
	return b.String(), nil
}

// RenderMarkdown parses and safely renders a Markdown source string.
func RenderMarkdown(src string) (template.HTML, error) {
	doc, err := Parse(src)
	if err != nil {
		return "", err
	}
	return Render(doc)
}

// OutgoingLinks returns unique sorted normalized page paths referenced by wiki links
// and internal links. Asset URLs, reserved paths and invalid paths are skipped.
func OutgoingLinks(doc model.Document) []string {
	set := make(map[string]struct{})
	add := func(raw string) {
		if raw == "" {
			return
		}
		if target, err := fsutil.NormalizePagePath(raw); err == nil {
			set[target] = struct{}{}
		}
	}
	var scan func([]model.Inline)
	scan = func(inlines []model.Inline) {
		for _, in := range inlines {
			switch in.Kind {
			case model.InlineWikiLink:
				add(in.Target)
			case model.InlineLink:
				if strings.HasPrefix(in.Href, "/") && !strings.HasPrefix(in.Href, "//") {
					u, err := url.Parse(in.Href)
					if err != nil {
						continue
					}
					p := strings.TrimPrefix(u.Path, "/")
					if strings.HasPrefix(p, "assets/") {
						continue
					}
					add(p)
				}
			}
		}
	}
	for _, block := range doc.Blocks {
		scan(block.Inlines)
		for _, item := range block.Items {
			scan(item)
		}
		if block.Type == model.BlockTable {
			scanTableInlines(block, scan)
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sortStrings(out)
	return out
}

// AssetIDs returns unique sorted asset IDs referenced by image/video blocks.
func AssetIDs(doc model.Document) []string {
	set := make(map[string]struct{})
	for _, block := range doc.Blocks {
		if block.Type == model.BlockImage || block.Type == model.BlockVideo {
			if id, err := AssetIDFromURL(block.Src); err == nil {
				set[id] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sortStrings(out)
	return out
}

// BlockHash returns a stable content hash of a block excluding its ID.
func BlockHash(block model.Block) string {
	copyBlock := block
	copyBlock.ID = ""
	body, err := serializeBlock(copyBlock)
	if err != nil {
		body = fmt.Sprintf("%+v", copyBlock)
	}
	sum := sha256.Sum256([]byte(block.Type + "\x00" + body))
	return hex.EncodeToString(sum[:])
}

// IsSubstantive reports whether a block contains a real, non-empty change.
func IsSubstantive(block model.Block) bool {
	hasText := func(inlines []model.Inline) bool {
		for _, in := range inlines {
			if strings.TrimSpace(in.Text) != "" || strings.TrimSpace(in.Target) != "" || strings.TrimSpace(in.Href) != "" {
				return true
			}
		}
		return false
	}
	switch block.Type {
	case model.BlockParagraph, model.BlockHeading, model.BlockBlockquote:
		return hasText(block.Inlines)
	case model.BlockBulletList, model.BlockOrderedList:
		for _, item := range block.Items {
			if hasText(item) {
				return true
			}
		}
		return false
	case model.BlockCodeBlock:
		return strings.TrimSpace(block.Code) != ""
	case model.BlockTable:
		return tableIsSubstantive(block)
	case model.BlockHorizontalRule, model.BlockImage, model.BlockVideo:
		return true
	default:
		return false
	}
}

func sortStrings(s []string) {
	// Small deterministic insertion sort avoids pulling sort into hot callers? keep stdlib.
	if len(s) < 2 {
		return
	}
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
