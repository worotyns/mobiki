// Package markdown implements Mobiki's canonical lossless Markdown subset:
// parsing, deterministic serialization, safe HTML rendering and helpers used by
// the editor, index and publishing layers.
package markdown

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/worotyns/mobiki/internal/model"
)

var (
	blockMarkerRe = regexp.MustCompile(`^<!--\s*block:([A-Za-z0-9_-]{1,64})\s*-->$`)
	headingRe     = regexp.MustCompile(`^(#{1,3})[ \t]+(.*)$`)
	unorderedRe   = regexp.MustCompile(`^- (.*)$`)
	orderedRe     = regexp.MustCompile(`^[0-9]+\. (.*)$`)
	quoteRe       = regexp.MustCompile(`^> ?(.*)$`)
	imageRe       = regexp.MustCompile(`^!\[((?:\\.|[^\]\\])*)\]\(([^()\s]+)\)$`)
	fenceRe       = regexp.MustCompile("^(`{3,})([A-Za-z0-9_+#.-]*)$")
)

// Parse parses Mobiki Markdown into a Document. It reads both the canonical
// clean Markdown format and legacy content with <!-- block:<id> --> markers;
// marker IDs are preserved on the parsed blocks while clean Markdown blocks
// have an empty ID until hydrated from page.json/draft block_ids. Unsupported or
// malformed structural constructs return an error.
func Parse(src string) (model.Document, error) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	if strings.TrimSpace(src) == "" {
		return model.Document{}, nil
	}
	lines := strings.Split(src, "\n")
	var doc model.Document
	i := 0
	for i < len(lines) {
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		id := ""
		if m := blockMarkerRe.FindStringSubmatch(lines[i]); m != nil {
			id = m[1]
			i++
			if i >= len(lines) || strings.TrimSpace(lines[i]) == "" || blockMarkerRe.MatchString(lines[i]) {
				doc.Blocks = append(doc.Blocks, model.Block{ID: id, Type: model.BlockParagraph})
				continue
			}
		}
		block, next, err := parseBlock(lines, i)
		if err != nil {
			return model.Document{}, err
		}
		block.ID = id
		doc.Blocks = append(doc.Blocks, block)
		i = next
	}
	return doc, nil
}

func looksLikeBlockStart(line string) bool {
	if line == "" || blockMarkerRe.MatchString(line) {
		return line != "" && blockMarkerRe.MatchString(line)
	}
	if line == emptyParagraphSentinel {
		return true
	}
	if fenceRe.MatchString(line) {
		return true
	}
	if line == ":::video" || strings.HasPrefix(line, ":::") {
		return true
	}
	if line == "---" {
		return true
	}
	if headingRe.MatchString(line) || unorderedRe.MatchString(line) || orderedRe.MatchString(line) ||
		quoteRe.MatchString(line) || imageRe.MatchString(line) {
		return true
	}
	return false
}

func parseBlock(lines []string, i int) (model.Block, int, error) {
	line := lines[i]

	if line == emptyParagraphSentinel {
		return model.Block{Type: model.BlockParagraph}, i + 1, nil
	}

	if m := fenceRe.FindStringSubmatch(line); m != nil {
		fence := m[1]
		lang := m[2]
		i++
		var codeLines []string
		closed := false
		for i < len(lines) {
			if lines[i] == fence {
				closed = true
				i++
				break
			}
			codeLines = append(codeLines, lines[i])
			i++
		}
		if !closed {
			return model.Block{}, i, fmt.Errorf("unterminated code fence")
		}
		return model.Block{Type: model.BlockCodeBlock, Language: lang, Code: strings.Join(codeLines, "\n")}, i, nil
	}

	if line == ":::video" {
		i++
		var content []string
		closed := false
		for i < len(lines) {
			if lines[i] == ":::" {
				closed = true
				i++
				break
			}
			content = append(content, lines[i])
			i++
		}
		if !closed {
			return model.Block{}, i, fmt.Errorf("unterminated video directive")
		}
		var src string
		for _, c := range content {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			if src != "" {
				return model.Block{}, i, fmt.Errorf("video directive accepts exactly one source line")
			}
			src = c
		}
		if src == "" {
			return model.Block{}, i, fmt.Errorf("video directive is missing a source")
		}
		if !ValidateVideoSrc(src) {
			return model.Block{}, i, fmt.Errorf("invalid video source %q", src)
		}
		return model.Block{Type: model.BlockVideo, Src: src}, i, nil
	}

	if block, next, ok, err := parseTableAt(lines, i); err != nil {
		return model.Block{}, i, err
	} else if ok {
		return block, next, nil
	}

	if line == "---" {
		return model.Block{Type: model.BlockHorizontalRule}, i + 1, nil
	}

	if m := headingRe.FindStringSubmatch(line); m != nil {
		inlines, err := parseInlines(m[2])
		if err != nil {
			return model.Block{}, i, err
		}
		return model.Block{Type: model.BlockHeading, Level: len(m[1]), Inlines: inlines}, i + 1, nil
	}

	if quoteRe.MatchString(line) {
		var parts []string
		for i < len(lines) {
			if blockMarkerRe.MatchString(lines[i]) || lines[i] == "" {
				break
			}
			m := quoteRe.FindStringSubmatch(lines[i])
			if m == nil {
				break
			}
			parts = append(parts, m[1])
			i++
		}
		inlines, err := parseInlines(strings.Join(parts, "\n"))
		if err != nil {
			return model.Block{}, i, err
		}
		return model.Block{Type: model.BlockBlockquote, Inlines: inlines}, i, nil
	}

	if unorderedRe.MatchString(line) {
		var items [][]model.Inline
		for i < len(lines) {
			m := unorderedRe.FindStringSubmatch(lines[i])
			if m == nil {
				break
			}
			inlines, err := parseInlines(m[1])
			if err != nil {
				return model.Block{}, i, err
			}
			items = append(items, inlines)
			i++
		}
		return model.Block{Type: model.BlockBulletList, Items: items}, i, nil
	}

	if orderedRe.MatchString(line) {
		var items [][]model.Inline
		for i < len(lines) {
			m := orderedRe.FindStringSubmatch(lines[i])
			if m == nil {
				break
			}
			inlines, err := parseInlines(m[1])
			if err != nil {
				return model.Block{}, i, err
			}
			items = append(items, inlines)
			i++
		}
		return model.Block{Type: model.BlockOrderedList, Items: items}, i, nil
	}

	if m := imageRe.FindStringSubmatch(line); m != nil {
		return model.Block{Type: model.BlockImage, Alt: unescapeAlt(m[1]), Src: m[2]}, i + 1, nil
	}

	// Paragraph: consecutive non-blank lines until a marker or another block start.
	var parts []string
	parts = append(parts, line)
	i++
	for i < len(lines) {
		if strings.TrimSpace(lines[i]) == "" || blockMarkerRe.MatchString(lines[i]) || looksLikeBlockStart(lines[i]) {
			break
		}
		if i+1 < len(lines) && looksLikeTableHeader(lines[i], lines[i+1]) {
			break
		}
		parts = append(parts, lines[i])
		i++
	}
	inlines, err := parseInlines(strings.Join(parts, "\n"))
	if err != nil {
		return model.Block{}, i, err
	}
	return model.Block{Type: model.BlockParagraph, Inlines: inlines}, i, nil
}

func unescapeAlt(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapeAlt(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '[', ']':
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
