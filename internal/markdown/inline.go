package markdown

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/model"
)

type inlineMarks struct {
	bold   bool
	italic bool
}

type inlineParser struct {
	s   string
	pos int
}

func parseInlines(s string) ([]model.Inline, error) {
	p := &inlineParser{s: s}
	out, _, err := p.parseSeq("", inlineMarks{})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func appendText(out *[]model.Inline, text string, m inlineMarks) {
	if text == "" {
		return
	}
	if n := len(*out); n > 0 {
		last := &(*out)[n-1]
		if last.Kind == model.InlineText && last.Text != "" && last.Href == "" && last.Target == "" &&
			last.Bold == m.bold && last.Italic == m.italic {
			last.Text += text
			return
		}
	}
	*out = append(*out, model.Inline{Kind: model.InlineText, Text: text, Bold: m.bold, Italic: m.italic})
}

func appendInline(out *[]model.Inline, in model.Inline) {
	if n := len(*out); n > 0 && in.Kind == model.InlineText && in.Text != "" {
		last := &(*out)[n-1]
		if last.Kind == model.InlineText && last.Href == "" && last.Target == "" &&
			last.Bold == in.Bold && last.Italic == in.Italic {
			last.Text += in.Text
			return
		}
	}
	*out = append(*out, in)
}

func (p *inlineParser) parseSeq(stop string, m inlineMarks) ([]model.Inline, bool, error) {
	var out []model.Inline
	for p.pos < len(p.s) {
		if stop != "" && strings.HasPrefix(p.s[p.pos:], stop) {
			p.pos += len(stop)
			return out, true, nil
		}
		switch {
		case p.s[p.pos] == '\\':
			if p.pos+1 < len(p.s) {
				r, size := utf8.DecodeRuneInString(p.s[p.pos+1:])
				appendText(&out, string(r), m)
				p.pos += 1 + size
			} else {
				appendText(&out, "\\", m)
				p.pos++
			}
		case strings.HasPrefix(p.s[p.pos:], "[["):
			if end := strings.Index(p.s[p.pos+2:], "]]"); end >= 0 {
				target := p.s[p.pos+2 : p.pos+2+end]
				if target != "" && !strings.ContainsAny(target, "\n\r") {
					appendInline(&out, model.Inline{Kind: model.InlineWikiLink, Target: target, Bold: m.bold, Italic: m.italic})
					p.pos += 2 + end + 2
					continue
				}
			}
			appendText(&out, "[[", m)
			p.pos += 2
		case p.s[p.pos] == '[':
			consumed, linked, ok, err := p.tryLink(m)
			if err != nil {
				return nil, false, err
			}
			if ok {
				out = append(out, linked...)
				p.pos += consumed
				continue
			}
			appendText(&out, "[", m)
			p.pos++
		case strings.HasPrefix(p.s[p.pos:], "**"):
			start := p.pos
			p.pos += 2
			inner, closed, err := p.parseSeq("**", inlineMarks{bold: true, italic: m.italic})
			if err != nil {
				return nil, false, err
			}
			if closed {
				out = append(out, inner...)
				continue
			}
			p.pos = start + 2
			appendText(&out, "**", m)
		case p.s[p.pos] == '*':
			start := p.pos
			p.pos++
			inner, closed, err := p.parseSeq("*", inlineMarks{bold: m.bold, italic: true})
			if err != nil {
				return nil, false, err
			}
			if closed {
				out = append(out, inner...)
				continue
			}
			p.pos = start + 1
			appendText(&out, "*", m)
		default:
			start := p.pos
			for p.pos < len(p.s) {
				c := p.s[p.pos]
				if c == '\\' || c == '*' || c == '[' {
					break
				}
				if stop != "" && strings.HasPrefix(p.s[p.pos:], stop) {
					break
				}
				p.pos++
			}
			if p.pos == start {
				appendText(&out, p.s[p.pos:p.pos+1], m)
				p.pos++
			} else {
				appendText(&out, p.s[start:p.pos], m)
			}
		}
	}
	return out, stop == "", nil
}

// tryLink attempts to parse [label](href) at p.pos. It returns consumed bytes and
// linked inlines on success. Nested links are flattened into one link.
func (p *inlineParser) tryLink(m inlineMarks) (int, []model.Inline, bool, error) {
	s := p.s
	i := p.pos + 1
	// Find unescaped closing bracket.
	closeLabel := -1
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == ']' {
			closeLabel = i
			break
		}
		i++
	}
	if closeLabel < 0 || closeLabel+1 >= len(s) || s[closeLabel+1] != '(' {
		return 0, nil, false, nil
	}
	hrefStart := closeLabel + 2
	j := hrefStart
	closeHref := -1
	for j < len(s) {
		if s[j] == '\\' && j+1 < len(s) {
			j += 2
			continue
		}
		if s[j] == ')' {
			closeHref = j
			break
		}
		if s[j] == '\n' || s[j] == '\r' {
			return 0, nil, false, nil
		}
		j++
	}
	if closeHref < 0 {
		return 0, nil, false, nil
	}
	label := s[p.pos+1 : closeLabel]
	rawHref := s[hrefStart:closeHref]
	href := unescapeHref(rawHref)
	sub := &inlineParser{s: label}
	inner, _, err := sub.parseSeq("", m)
	if err != nil {
		return 0, nil, false, err
	}
	var linked []model.Inline
	for _, in := range inner {
		in.Bold = m.bold || in.Bold
		in.Italic = m.italic || in.Italic
		if in.Kind == model.InlineWikiLink {
			in = model.Inline{Kind: model.InlineText, Text: in.Target, Bold: in.Bold, Italic: in.Italic}
		}
		in.Kind = model.InlineLink
		in.Href = href
		in.Target = ""
		linked = append(linked, in)
	}
	if len(linked) == 0 {
		linked = append(linked, model.Inline{Kind: model.InlineLink, Text: "", Href: href, Bold: m.bold, Italic: m.italic})
	}
	return (closeHref + 1) - p.pos, linked, true, nil
}

func unescapeHref(s string) string {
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

func escapeInlineText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '*', '[', ']', '<', '>':
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapeHref(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == ')' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func serializeInlines(inlines []model.Inline) (string, error) {
	var b strings.Builder
	for _, in := range inlines {
		var body string
		switch in.Kind {
		case model.InlineText, "":
			body = escapeInlineText(in.Text)
		case model.InlineLink:
			body = "[" + escapeInlineText(in.Text) + "](" + escapeHref(in.Href) + ")"
		case model.InlineWikiLink:
			if in.Target == "" || strings.ContainsAny(in.Target, "\n\r[]") {
				return "", fmt.Errorf("invalid wiki link target %q", in.Target)
			}
			body = "[[" + in.Target + "]]"
		default:
			return "", fmt.Errorf("unsupported inline kind %q", in.Kind)
		}
		switch {
		case in.Bold && in.Italic:
			body = "***" + body + "***"
		case in.Bold:
			body = "**" + body + "**"
		case in.Italic:
			body = "*" + body + "*"
		}
		b.WriteString(body)
	}
	return b.String(), nil
}
