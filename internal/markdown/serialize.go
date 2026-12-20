package markdown

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/worotyns/mobiki/internal/model"
)

var langRe = regexp.MustCompile(`^[A-Za-z0-9_+#.-]{0,32}$`)

// emptyParagraphSentinel is the canonical clean-Markdown representation of an
// empty paragraph block. User text consisting of a single backslash always
// serializes as "\\", so this line is unambiguous.
const emptyParagraphSentinel = `\`

// Serialize produces the canonical Mobiki Markdown representation: clean,
// standard Markdown with no block ID markers. Top-level blocks are separated by
// a blank line and the output ends with a single newline unless the document is
// empty. Block identity lives in page.json / draft sidecar block_ids instead.
func Serialize(doc model.Document) (string, error) {
	if len(doc.Blocks) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(doc.Blocks))
	for _, block := range doc.Blocks {
		body, err := serializeBlock(block)
		if err != nil {
			return "", err
		}
		parts = append(parts, body)
	}
	return strings.Join(parts, "\n\n") + "\n", nil
}

func serializeBlock(block model.Block) (string, error) {
	switch block.Type {
	case model.BlockParagraph:
		body, err := serializeInlines(block.Inlines)
		if err != nil {
			return "", err
		}
		if body == "" {
			// An empty paragraph is encoded as a single escaped line break so it
			// survives a clean-Markdown round trip without HTML markers.
			return emptyParagraphSentinel, nil
		}
		lines := strings.Split(body, "\n")
		for i := range lines {
			if i+1 < len(lines) && looksLikeTableHeader(lines[i], lines[i+1]) {
				// Escape pipes so a paragraph line pair cannot be re-read as a
				// table header and delimiter.
				lines[i] = escapeUnescapedPipes(lines[i])
				continue
			}
			if looksLikeBlockStart(lines[i]) || blockMarkerRe.MatchString(lines[i]) {
				lines[i] = "\\" + lines[i]
			}
		}
		return strings.Join(lines, "\n"), nil

	case model.BlockHeading:
		if block.Level < 1 || block.Level > 3 {
			return "", fmt.Errorf("unsupported heading level %d", block.Level)
		}
		body, err := serializeInlines(block.Inlines)
		if err != nil {
			return "", err
		}
		if strings.ContainsAny(body, "\n\r") {
			return "", fmt.Errorf("heading content cannot contain a newline")
		}
		return strings.Repeat("#", block.Level) + " " + body, nil

	case model.BlockBulletList, model.BlockOrderedList:
		var lines []string
		for idx, item := range block.Items {
			body, err := serializeInlines(item)
			if err != nil {
				return "", err
			}
			if strings.ContainsAny(body, "\n\r") {
				return "", fmt.Errorf("list item content cannot contain a newline")
			}
			if block.Type == model.BlockBulletList {
				lines = append(lines, "- "+body)
			} else {
				lines = append(lines, fmt.Sprintf("%d. %s", idx+1, body))
			}
		}
		return strings.Join(lines, "\n"), nil

	case model.BlockBlockquote:
		body, err := serializeInlines(block.Inlines)
		if err != nil {
			return "", err
		}
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			lines[i] = "> " + line
		}
		return strings.Join(lines, "\n"), nil

	case model.BlockCodeBlock:
		if !langRe.MatchString(block.Language) {
			return "", fmt.Errorf("invalid code block language %q", block.Language)
		}
		fenceLen := 3
		run := 0
		for i := 0; i < len(block.Code); i++ {
			if block.Code[i] == '`' {
				run++
				if run+1 > fenceLen {
					fenceLen = run + 1
				}
			} else {
				run = 0
			}
		}
		fence := strings.Repeat("`", fenceLen)
		var b strings.Builder
		b.WriteString(fence)
		b.WriteString(block.Language)
		b.WriteString("\n")
		if block.Code != "" {
			b.WriteString(block.Code)
			b.WriteString("\n")
		}
		b.WriteString(fence)
		return b.String(), nil

	case model.BlockHorizontalRule:
		return "---", nil

	case model.BlockImage:
		return "![" + escapeAlt(block.Alt) + "](" + block.Src + ")", nil

	case model.BlockVideo:
		if block.Src == "" || strings.ContainsAny(block.Src, "\n\r") || !ValidateVideoSrc(block.Src) {
			return "", fmt.Errorf("invalid video source %q", block.Src)
		}
		src, err := ParseVideoSource(block.Src)
		if err != nil {
			return "", err
		}
		return ":::video\n" + src.Src + "\n:::", nil

	case model.BlockTable:
		return serializeTable(block)

	default:
		return "", fmt.Errorf("unsupported block type %q", block.Type)
	}
}
