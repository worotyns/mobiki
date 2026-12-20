package diff

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func reconstruct(t *testing.T, ops []Line) (string, string) {
	t.Helper()
	var oldLines, newLines []string
	for _, op := range ops {
		switch op.Kind {
		case Equal:
			if op.OldLine == 0 || op.NewLine == 0 {
				t.Fatalf("equal op missing line numbers: %+v", op)
			}
			oldLines = append(oldLines, op.Text)
			newLines = append(newLines, op.Text)
		case Delete:
			if op.OldLine == 0 || op.NewLine != 0 {
				t.Fatalf("delete op has wrong line numbers: %+v", op)
			}
			oldLines = append(oldLines, op.Text)
		case Insert:
			if op.NewLine == 0 || op.OldLine != 0 {
				t.Fatalf("insert op has wrong line numbers: %+v", op)
			}
			newLines = append(newLines, op.Text)
		default:
			t.Fatalf("unknown kind: %+v", op)
		}
	}
	join := func(lines []string) string {
		if len(lines) == 0 {
			return ""
		}
		return strings.Join(lines, "\n") + "\n"
	}
	return join(oldLines), join(newLines)
}

func normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if s == "" {
		return ""
	}
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s
}

func TestDiffIdenticalAndEmpty(t *testing.T) {
	for _, content := range []string{"", "one line\n", "a\n\nb\n", "zażółć gęślą jaźń\n日本語\n"} {
		ops := Operations(content, content)
		oldOut, newOut := reconstruct(t, ops)
		if normalize(content) != oldOut || normalize(content) != newOut {
			t.Fatalf("identical %q reconstruct = %q / %q", content, oldOut, newOut)
		}
		res := Diff(content, content, DefaultContext)
		if res.Changed || res.Added != 0 || res.Removed != 0 || len(res.Hunks) != 0 {
			t.Fatalf("identical %q diff = %+v", content, res)
		}
	}
}

func TestDiffInsertAndDeleteAll(t *testing.T) {
	res := Diff("", "alpha\nbeta\n", 3)
	if !res.Changed || res.Added != 2 || res.Removed != 0 {
		t.Fatalf("empty->content = %+v", res)
	}
	if len(res.Hunks) != 1 {
		t.Fatalf("hunks = %+v", res.Hunks)
	}
	h := res.Hunks[0]
	if h.OldStart != 0 || h.OldCount != 0 || h.NewStart != 1 || h.NewCount != 2 {
		t.Fatalf("insert hunk header = %+v", h)
	}
	if len(h.Lines) != 2 || h.Lines[0].Kind != Insert || h.Lines[0].Sign() != "+" || h.Lines[0].Text != "alpha" {
		t.Fatalf("insert hunk lines = %+v", h.Lines)
	}

	res = Diff("alpha\nbeta\n", "", 3)
	if !res.Changed || res.Added != 0 || res.Removed != 2 {
		t.Fatalf("content->empty = %+v", res)
	}
	h = res.Hunks[0]
	if h.OldStart != 1 || h.OldCount != 2 || h.NewStart != 0 || h.NewCount != 0 {
		t.Fatalf("delete hunk header = %+v", h)
	}
	if h.Lines[0].Kind != Delete || h.Lines[0].Sign() != "-" {
		t.Fatalf("delete hunk lines = %+v", h.Lines)
	}
}

func TestDiffChangeWithContext(t *testing.T) {
	from := "l1\nl2\nl3\nl4\nold\nl6\nl7\nl8\n"
	to := "l1\nl2\nl3\nl4\nnew\nl6\nl7\nl8\n"
	res := Diff(from, to, 3)
	if !res.Changed || res.Added != 1 || res.Removed != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Hunks) != 1 {
		t.Fatalf("hunks = %+v", res.Hunks)
	}
	h := res.Hunks[0]
	if h.OldStart != 2 || h.OldCount != 7 || h.NewStart != 2 || h.NewCount != 7 {
		t.Fatalf("hunk range = %+v", h)
	}
	wantKinds := []Kind{Equal, Equal, Equal, Delete, Insert, Equal, Equal, Equal}
	if len(h.Lines) != len(wantKinds) {
		t.Fatalf("lines = %+v", h.Lines)
	}
	for i, want := range wantKinds {
		if h.Lines[i].Kind != want {
			t.Fatalf("line %d kind = %v, want %v (%+v)", i, h.Lines[i].Kind, want, h.Lines[i])
		}
	}
	// Context line numbers are absolute, not hunk-relative.
	if h.Lines[0].OldLine != 2 || h.Lines[0].NewLine != 2 {
		t.Fatalf("first context line = %+v", h.Lines[0])
	}
	if h.Lines[3].OldLine != 5 || h.Lines[3].NewLine != 0 {
		t.Fatalf("deleted line = %+v", h.Lines[3])
	}
	if h.Lines[4].OldLine != 0 || h.Lines[4].NewLine != 5 {
		t.Fatalf("inserted line = %+v", h.Lines[4])
	}
}

func TestDiffMultipleHunksAndMerging(t *testing.T) {
	var fromLines []string
	for i := 1; i <= 30; i++ {
		fromLines = append(fromLines, fmt.Sprintf("line %02d", i))
	}
	toLines := append([]string(nil), fromLines...)
	toLines[1] = "changed 02"
	toLines[27] = "changed 28"
	from := strings.Join(fromLines, "\n") + "\n"
	to := strings.Join(toLines, "\n") + "\n"

	res := Diff(from, to, 3)
	if len(res.Hunks) != 2 {
		t.Fatalf("expected 2 hunks, got %d: %+v", len(res.Hunks), res.Hunks)
	}
	if res.Hunks[0].OldStart != 1 || res.Hunks[0].OldCount != 5 {
		t.Fatalf("hunk 0 = %+v", res.Hunks[0])
	}
	if res.Hunks[1].OldStart != 25 || res.Hunks[1].OldCount != 6 {
		t.Fatalf("hunk 1 = %+v", res.Hunks[1])
	}

	// Changes separated by exactly six context lines merge into one hunk when
	// context is 3 (the context windows touch).
	toLines = append([]string(nil), fromLines...)
	toLines[4] = "changed 05"
	toLines[11] = "changed 12"
	from = strings.Join(fromLines, "\n") + "\n"
	to = strings.Join(toLines, "\n") + "\n"
	res = Diff(from, to, 3)
	if len(res.Hunks) != 1 {
		t.Fatalf("expected merged hunk, got %d: %+v", len(res.Hunks), res.Hunks)
	}

	// With zero context only changed lines remain and hunks separate cleanly.
	res = Diff("a\nb\nc\n", "a\nB\nc\n", 0)
	if len(res.Hunks) != 1 || len(res.Hunks[0].Lines) != 2 {
		t.Fatalf("zero-context diff = %+v", res)
	}
}

func TestDiffUnicodeCRLFAndNoTrailingNewline(t *testing.T) {
	from := "zażółć\r\n日本語 😀\r\nend"
	to := "zażółć\n日本語 ✨\nend\n"
	res := Diff(from, to, 1)
	if !res.Changed || res.Added != 1 || res.Removed != 1 {
		t.Fatalf("unicode diff = %+v", res)
	}
	if len(res.Hunks) != 1 || res.Hunks[0].Lines[1].Text != "日本語 😀" || res.Hunks[0].Lines[2].Text != "日本語 ✨" {
		t.Fatalf("unicode hunk = %+v", res.Hunks)
	}
}

func TestDiffLargeDocument(t *testing.T) {
	const n = 4000
	fromLines := make([]string, n)
	toLines := make([]string, n)
	for i := range fromLines {
		fromLines[i] = fmt.Sprintf("line %04d with some markdown content", i)
		toLines[i] = fromLines[i]
	}
	toLines[10] = "inserted near start"
	toLines[n/2] = "modified in the middle"
	toLines = append(toLines[:n-5], append([]string{"added tail"}, toLines[n-5:]...)...)
	from := strings.Join(fromLines, "\n") + "\n"
	to := strings.Join(toLines, "\n") + "\n"

	res := Diff(from, to, DefaultContext)
	if !res.Changed || res.Added != 3 || res.Removed != 2 {
		t.Fatalf("large diff counts = %+v", res)
	}
	if len(res.Hunks) != 3 {
		t.Fatalf("large diff hunks = %d", len(res.Hunks))
	}
	ops := Operations(from, to)
	oldOut, newOut := reconstruct(t, ops)
	if oldOut != from || newOut != to {
		t.Fatalf("large diff did not reconstruct inputs")
	}
}

func TestDiffRandomProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(12345))
	vocab := []string{"alpha", "beta", "gamma", "delta", "", "zażółć", "<script>", "x"}
	for iter := 0; iter < 300; iter++ {
		n := rng.Intn(40)
		oldLines := make([]string, n)
		for i := range oldLines {
			oldLines[i] = vocab[rng.Intn(len(vocab))]
		}
		newLines := append([]string(nil), oldLines...)
		edits := rng.Intn(8)
		for e := 0; e < edits; e++ {
			switch rng.Intn(3) {
			case 0: // insert
				pos := rng.Intn(len(newLines) + 1)
				val := vocab[rng.Intn(len(vocab))]
				newLines = append(newLines[:pos], append([]string{val}, newLines[pos:]...)...)
			case 1: // delete
				if len(newLines) > 0 {
					pos := rng.Intn(len(newLines))
					newLines = append(newLines[:pos], newLines[pos+1:]...)
				}
			case 2: // replace
				if len(newLines) > 0 {
					pos := rng.Intn(len(newLines))
					newLines[pos] = vocab[rng.Intn(len(vocab))]
				}
			}
		}
		oldText := ""
		if len(oldLines) > 0 {
			oldText = strings.Join(oldLines, "\n") + "\n"
		}
		newText := ""
		if len(newLines) > 0 {
			newText = strings.Join(newLines, "\n") + "\n"
		}
		ops := Operations(oldText, newText)
		oldOut, newOut := reconstruct(t, ops)
		if oldOut != oldText || newOut != newText {
			t.Fatalf("iter %d reconstruct mismatch\nold=%q\ngotOld=%q\nnew=%q\ngotNew=%q", iter, oldText, oldOut, newText, newOut)
		}
		res := Diff(oldText, newText, DefaultContext)
		wantAdded, wantRemoved := 0, 0
		for _, op := range ops {
			switch op.Kind {
			case Insert:
				wantAdded++
			case Delete:
				wantRemoved++
			}
		}
		if res.Added != wantAdded || res.Removed != wantRemoved {
			t.Fatalf("iter %d counts = %d/%d want %d/%d", iter, res.Added, res.Removed, wantAdded, wantRemoved)
		}
		if (wantAdded > 0 || wantRemoved > 0) != res.Changed {
			t.Fatalf("iter %d changed = %v", iter, res.Changed)
		}
		// Every operation must appear in a hunk in order.
		var hunkOps []Line
		for _, h := range res.Hunks {
			hunkOps = append(hunkOps, h.Lines...)
		}
		if res.Changed {
			changeSeen := 0
			for _, op := range ops {
				if op.Kind != Equal {
					changeSeen++
				}
			}
			if changeSeen == 0 {
				t.Fatalf("iter %d changed without change ops", iter)
			}
			hunkChanges := 0
			for _, op := range hunkOps {
				if op.Kind != Equal {
					hunkChanges++
				}
			}
			if hunkChanges != changeSeen {
				t.Fatalf("iter %d hunk changes = %d, ops changes = %d", iter, hunkChanges, changeSeen)
			}
		}
	}
}
