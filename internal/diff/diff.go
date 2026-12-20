// Package diff computes line-based diffs using a pure-Go Myers algorithm with
// linear space and no external dependencies.
package diff

import "strings"

// DefaultContext is the number of unchanged lines shown around each change in
// unified diff hunks.
const DefaultContext = 3

// Kind describes a single line operation in a diff.
type Kind int

const (
	// Equal marks an unchanged line.
	Equal Kind = iota
	// Delete marks a line only present in the "from" text.
	Delete
	// Insert marks a line only present in the "to" text.
	Insert
)

// String returns a stable operation name.
func (k Kind) String() string {
	switch k {
	case Delete:
		return "delete"
	case Insert:
		return "insert"
	default:
		return "equal"
	}
}

// Line is one operation in a diff together with its 1-based source line
// numbers. OldLine is 0 for insertions and NewLine is 0 for deletions.
type Line struct {
	Kind    Kind
	Text    string
	OldLine int
	NewLine int
}

// Sign returns the unified diff marker for the line.
func (l Line) Sign() string {
	switch l.Kind {
	case Delete:
		return "-"
	case Insert:
		return "+"
	default:
		return " "
	}
}

// Class returns a CSS class identifying the line kind.
func (l Line) Class() string {
	switch l.Kind {
	case Delete:
		return "diff-del"
	case Insert:
		return "diff-add"
	default:
		return "diff-ctx"
	}
}

// Hunk is a contiguous section of a unified diff including context lines.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Lines    []Line
}

// Result is the outcome of comparing two texts line by line.
type Result struct {
	Hunks   []Hunk
	Added   int
	Removed int
	Changed bool
}

// splitLines splits content into logical lines. Empty input has no lines; a
// trailing newline terminates the last line rather than producing an extra
// empty one. CRLF and lone CR are normalized to LF for stable diffs.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if strings.HasSuffix(s, "\n") {
		s = s[:len(s)-1]
	}
	return strings.Split(s, "\n")
}

type rawOp struct {
	kind Kind
	text string
}

// Operations compares from and to line by line and returns the complete list
// of equal/delete/insert operations with source line numbers.
func Operations(from, to string) []Line {
	raw := diffLines(splitLines(from), splitLines(to))
	out := make([]Line, 0, len(raw))
	oldN, newN := 0, 0
	for _, r := range raw {
		line := Line{Kind: r.kind, Text: r.text}
		switch r.kind {
		case Equal:
			oldN++
			newN++
			line.OldLine = oldN
			line.NewLine = newN
		case Delete:
			oldN++
			line.OldLine = oldN
		case Insert:
			newN++
			line.NewLine = newN
		}
		out = append(out, line)
	}
	return out
}

// Diff compares from and to line by line and returns unified diff hunks with
// the given number of context lines, plus added/removed line counts. A
// negative context is treated as zero.
func Diff(from, to string, context int) Result {
	if context < 0 {
		context = 0
	}
	ops := Operations(from, to)
	var res Result
	for _, op := range ops {
		switch op.Kind {
		case Insert:
			res.Added++
		case Delete:
			res.Removed++
		}
	}
	if res.Added == 0 && res.Removed == 0 {
		return res
	}
	res.Changed = true

	type span struct{ start, end int }
	spans := make([]span, 0)
	for i := 0; i < len(ops); {
		if ops[i].Kind == Equal {
			i++
			continue
		}
		start := i
		for i < len(ops) && ops[i].Kind != Equal {
			i++
		}
		end := i
		s := start - context
		if s < 0 {
			s = 0
		}
		e := end + context
		if e > len(ops) {
			e = len(ops)
		}
		if len(spans) > 0 && s <= spans[len(spans)-1].end {
			if e > spans[len(spans)-1].end {
				spans[len(spans)-1].end = e
			}
		} else {
			spans = append(spans, span{s, e})
		}
	}

	oldSeen, newSeen := 0, 0
	pos := 0
	for _, sp := range spans {
		for pos < sp.start {
			if ops[pos].Kind != Insert {
				oldSeen++
			}
			if ops[pos].Kind != Delete {
				newSeen++
			}
			pos++
		}
		lines := append([]Line(nil), ops[sp.start:sp.end]...)
		oldCount, newCount := 0, 0
		for _, line := range lines {
			if line.Kind != Insert {
				oldCount++
			}
			if line.Kind != Delete {
				newCount++
			}
		}
		oldStart := oldSeen + 1
		if oldCount == 0 {
			oldStart = oldSeen
		}
		newStart := newSeen + 1
		if newCount == 0 {
			newStart = newSeen
		}
		res.Hunks = append(res.Hunks, Hunk{
			OldStart: oldStart,
			OldCount: oldCount,
			NewStart: newStart,
			NewCount: newCount,
			Lines:    lines,
		})
		for pos < sp.end {
			if ops[pos].Kind != Insert {
				oldSeen++
			}
			if ops[pos].Kind != Delete {
				newSeen++
			}
			pos++
		}
	}
	return res
}

func diffLines(a, b []string) []rawOp {
	// Trim the common prefix.
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	// Trim the common suffix without overlapping the prefix.
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix &&
		a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	out := make([]rawOp, 0, len(a)+len(b))
	for i := 0; i < prefix; i++ {
		out = append(out, rawOp{kind: Equal, text: a[i]})
	}
	out = append(out, diffMiddle(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix])...)
	for i := len(a) - suffix; i < len(a); i++ {
		out = append(out, rawOp{kind: Equal, text: a[i]})
	}
	return out
}

func diffMiddle(a, b []string) []rawOp {
	if len(a) == 0 {
		out := make([]rawOp, len(b))
		for i, s := range b {
			out[i] = rawOp{kind: Insert, text: s}
		}
		return out
	}
	if len(b) == 0 {
		out := make([]rawOp, len(a))
		for i, s := range a {
			out[i] = rawOp{kind: Delete, text: s}
		}
		return out
	}
	x, y, ok := bisect(a, b)
	if !ok || (x == 0 && y == 0) || (x == len(a) && y == len(b)) {
		out := make([]rawOp, 0, len(a)+len(b))
		for _, s := range a {
			out = append(out, rawOp{kind: Delete, text: s})
		}
		for _, s := range b {
			out = append(out, rawOp{kind: Insert, text: s})
		}
		return out
	}
	left := diffLines(a[:x], b[:y])
	right := diffLines(a[x:], b[y:])
	return append(left, right...)
}

// bisect finds the middle snake of a shortest edit script using Myers'
// bidirectional algorithm in linear space (the approach used by
// diff-match-patch). It returns a split point (x, y) on the edit path.
func bisect(a, b []string) (int, int, bool) {
	n, m := len(a), len(b)
	maxD := (n + m + 1) / 2
	vOffset := maxD
	vLength := 2*maxD + 1
	v1 := make([]int, vLength)
	v2 := make([]int, vLength)
	for i := range v1 {
		v1[i] = -1
		v2[i] = -1
	}
	v1[vOffset+1] = 0
	v2[vOffset+1] = 0
	delta := n - m
	front := delta%2 != 0
	k1start, k1end, k2start, k2end := 0, 0, 0, 0

	for d := 0; d < maxD; d++ {
		for k1 := -d + k1start; k1 <= d-k1end; k1 += 2 {
			k1Offset := vOffset + k1
			var x1 int
			if k1 == -d || (k1 != d && v1[k1Offset-1] < v1[k1Offset+1]) {
				x1 = v1[k1Offset+1]
			} else {
				x1 = v1[k1Offset-1] + 1
			}
			y1 := x1 - k1
			for x1 < n && y1 < m && x1 >= 0 && y1 >= 0 && a[x1] == b[y1] {
				x1++
				y1++
			}
			v1[k1Offset] = x1
			if x1 > n {
				k1end += 2
			} else if y1 > m {
				k1start += 2
			} else if front {
				k2Offset := vOffset + delta - k1
				if k2Offset >= 0 && k2Offset < vLength && v2[k2Offset] != -1 {
					x2 := n - v2[k2Offset]
					if x1 >= x2 {
						return x1, y1, true
					}
				}
			}
		}

		for k2 := -d + k2start; k2 <= d-k2end; k2 += 2 {
			k2Offset := vOffset + k2
			var x2 int
			if k2 == -d || (k2 != d && v2[k2Offset-1] < v2[k2Offset+1]) {
				x2 = v2[k2Offset+1]
			} else {
				x2 = v2[k2Offset-1] + 1
			}
			y2 := x2 - k2
			for x2 < n && y2 < m && x2 >= 0 && y2 >= 0 && a[n-x2-1] == b[m-y2-1] {
				x2++
				y2++
			}
			v2[k2Offset] = x2
			if x2 > n {
				k2end += 2
			} else if y2 > m {
				k2start += 2
			} else if !front {
				k1Offset := vOffset + delta - k2
				if k1Offset >= 0 && k1Offset < vLength && v1[k1Offset] != -1 {
					x1 := v1[k1Offset]
					y1 := x1 - (k1Offset - vOffset)
					x2 := n - x2
					if x1 >= x2 {
						return x1, y1, true
					}
				}
			}
		}
	}
	return 0, 0, false
}
