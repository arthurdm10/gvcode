package layout

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gioui.org/text"
	"github.com/oligo/gvcode/internal/buffer"
	"golang.org/x/image/math/fixed"
)

func TestFoldsFollowEdits(t *testing.T) {
	const doc = "a\nb\nc\nd\ne\nf\n" // each line is 2 runes
	tests := []struct {
		name       string
		start, end int
		text       string
		want       []FoldRange
	}{
		{"typing on a line", 0, 0, "x", []FoldRange{{2, 3}}},
		{"line added above", 0, 0, "x\n", []FoldRange{{3, 4}}},
		{"line removed above", 0, 2, "", []FoldRange{{1, 2}}},
		{"line added after the header", 3, 3, "\n", []FoldRange{{2, 4}}},
		{"line added inside", 5, 5, "\nx", []FoldRange{{2, 4}}},
		{"line removed inside", 4, 6, "", []FoldRange{{2, 2}}},
		{"all folded lines removed", 4, 8, "", nil},
		{"line added below", 8, 8, "x\n", []FoldRange{{2, 3}}},
		{"removed across the end", 6, 10, "", nil},
		{"removed across the header", 0, 6, "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf := buffer.NewTextSource()
			buf.SetText([]byte(doc))
			shaper := text.NewShaper()
			params := text.Parameters{PxPerEm: fixed.I(14), MaxWidth: 400}
			tl := NewTextLayout(buf)
			tl.Layout(shaper, &params, 4, false)
			tl.SetFolds([]FoldRange{{2, 3}})
			tl.Layout(shaper, &params, 4, false)

			buf.Replace(tc.start, tc.end, tc.text)
			gotDims := tl.Layout(shaper, &params, 4, false)
			if !slices.Equal(tl.Folds(), tc.want) {
				t.Fatalf("folds = %v, want %v", tl.Folds(), tc.want)
			}

			fresh := NewTextLayout(buf)
			fresh.SetFolds(tc.want)
			if wantDims := fresh.Layout(shaper, &params, 4, false); gotDims != wantDims {
				t.Errorf("dimensions = %v, want %v", gotDims, wantDims)
			}
			if !reflect.DeepEqual(tl.Lines, fresh.Lines) {
				t.Error("cached lines differ from a fresh layout")
			}
			if !reflect.DeepEqual(tl.Paragraphs, fresh.Paragraphs) {
				t.Error("cached paragraphs differ from a fresh layout")
			}
			if !slices.Equal(allPositions(&tl), allPositions(&fresh)) {
				t.Error("cached positions differ from a fresh layout")
			}
		})
	}
}

func TestFoldedLinesTakeNoHeight(t *testing.T) {
	buf := buffer.NewTextSource()
	buf.SetText([]byte("a\nb\nc\nd\n" + strings.Repeat("wide ", 20) + "\ne\n"))
	shaper := text.NewShaper()
	params := text.Parameters{PxPerEm: fixed.I(14), MaxWidth: 4000}
	tl := NewTextLayout(buf)
	open := tl.Layout(shaper, &params, 4, false)
	height := tl.Lines[1].YOff - tl.Lines[0].YOff
	if height <= 0 {
		t.Fatalf("line height = %d", height)
	}

	// A nested fold changes nothing while the outer one is closed.
	tl.SetFolds([]FoldRange{{3, 3}, {2, 4}, {0, 2}, {3, 1}})
	folded := tl.Layout(shaper, &params, 4, false)

	if want := []FoldRange{{2, 4}, {3, 3}}; !slices.Equal(tl.Folds(), want) {
		t.Fatalf("folds = %v, want %v", tl.Folds(), want)
	}
	if got := open.Size.Y - folded.Size.Y; got != 3*height {
		t.Errorf("height shrank by %d, want %d", got, 3*height)
	}
	if folded.Size.X >= open.Size.X {
		t.Error("a folded line still sets the width")
	}
	if got := tl.Lines[5].YOff - tl.Lines[1].YOff; got != height {
		t.Errorf("line after the fold is %d below the header, want %d", got, height)
	}
	for _, x := range []int{0, 5, 300} {
		if pos := tl.ClosestToXY(fixed.I(x), tl.Lines[1].YOff); pos.LineCol.Line != 1 {
			t.Errorf("click at x=%d hit line %d, want the header", x, pos.LineCol.Line)
		}
	}

	tl.SetFolds(nil)
	if got := tl.Layout(shaper, &params, 4, false); got != open {
		t.Errorf("unfolded dimensions = %v, want %v", got, open)
	}
}
