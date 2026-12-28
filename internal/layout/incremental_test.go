package layout

import (
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"gioui.org/text"
	"github.com/oligo/gvcode/internal/buffer"
	"golang.org/x/image/math/fixed"
)

// allPositions returns the caret positions of the whole document, made in one
// go as insertPosition does within a line.
func allPositions(tl *TextLayout) []CombinedPos {
	tl.positions = nil
	for i, line := range tl.Lines {
		tl.indexGlyphs(i, line)
	}
	all := tl.positions
	tl.positions = nil
	return all
}

// The searches over allPositions that define what the lookups by line return.
type positionList []CombinedPos

func (ps positionList) closestToRune(runeIdx int) (CombinedPos, int) {
	i := sort.Search(len(ps), func(i int) bool { return ps[i].Runes >= runeIdx })
	if i < len(ps) && ps[i].Runes == runeIdx {
		return ps[i], i
	}
	i = max(i-1, 0)
	return ps[i], i
}

func (ps positionList) closestToLineCol(lineCol ScreenPos) CombinedPos {
	i := sort.Search(len(ps), func(i int) bool {
		at := ps[i].LineCol
		return at.Line > lineCol.Line || at.Line == lineCol.Line && at.Col >= lineCol.Col
	})
	if i < len(ps) && ps[i].LineCol == lineCol {
		return ps[i]
	}
	return ps[max(i-1, 0)]
}

func (ps positionList) closestToXY(tl *TextLayout, x fixed.Int26_6, y int) CombinedPos {
	i := sort.Search(len(ps), func(i int) bool { return ps[i].Y+ps[i].Descent.Round() >= y })
	if i == len(ps) {
		last := ps[i-1]
		if tl.LineHidden(last.LineCol.Line) {
			return ps.closestToLineCol(ScreenPos{Line: tl.VisibleLine(last.LineCol.Line, -1), Col: math.MaxInt})
		}
		return last
	}
	if line := ps[i].LineCol.Line; tl.LineHidden(line) {
		header := tl.VisibleLine(line, -1)
		i = sort.Search(len(ps), func(i int) bool { return ps[i].LineCol.Line >= header })
	}
	closest := ps[i]
	for _, p := range ps[i+1:] {
		if p.LineCol.Line != ps[i].LineCol.Line {
			break
		}
		if dist(p.X, x).Round() == 0 {
			return p
		}
		if dist(p.X, x) < dist(closest.X, x) {
			closest = p
		}
	}
	return closest
}

func (ps positionList) increment(pos CombinedPos) (CombinedPos, bool) {
	at, i := ps.closestToRune(pos.Runes)
	for at != pos && i+1 < len(ps) {
		i++
		at = ps[i]
	}
	if i+1 < len(ps) {
		return ps[i+1], false
	}
	return at, true
}

func checkLookups(t *testing.T, tl *TextLayout, rng *rand.Rand) {
	t.Helper()
	ps := positionList(allPositions(tl))
	last := ps[len(ps)-1]
	for range 12 {
		r := rng.IntN(last.Runes+4) - 1
		want, _ := ps.closestToRune(r)
		if got := tl.ClosestToRune(r); got != want {
			t.Fatalf("closest to rune %d = %v, want %v", r, got, want)
		}
		pos := ps[rng.IntN(len(ps))]
		wantNext, wantEOF := ps.increment(pos)
		if got, eof := tl.incrementPosition(pos); got != wantNext || eof != wantEOF {
			t.Fatalf("after %v = %v %v, want %v %v", pos, got, eof, wantNext, wantEOF)
		}
		at := ScreenPos{Line: rng.IntN(len(tl.Lines)+2) - 1, Col: rng.IntN(20) - 1}
		if rng.IntN(5) == 0 {
			at.Col = math.MaxInt
		}
		if got, want := tl.ClosestToLineCol(at), ps.closestToLineCol(at); got != want {
			t.Fatalf("closest to %+v = %v, want %v", at, got, want)
		}
		x, y := fixed.I(rng.IntN(200)-10), rng.IntN(last.Y+60)-20
		if got, want := tl.ClosestToXY(x, y), ps.closestToXY(tl, x, y); got != want {
			t.Fatalf("closest to %v,%d = %v, want %v", x, y, got, want)
		}
	}
}

// After any edit, the layout is what a new one of the same text would be.
func TestIncrementalLayoutMatchesFresh(t *testing.T) {
	pieces := []string{
		"", "a", "mov rax, 1", "\n", "\n\n", "a\n", "a\na\n", "\t", " ", "é", "e\u0301", "😀", "\r\n",
		"שלום abc", "a long line that has to wrap somewhere", "b\nc\nd",
	}
	seeds := uint64(60)
	if testing.Short() {
		seeds = 10
	}
	shaper := text.NewShaper()
	for seed := range seeds {
		rng := rand.New(rand.NewPCG(seed, 7))
		wrap, folding := seed%2 == 0, seed%3 == 0
		buf := buffer.NewTextSource()
		var doc strings.Builder
		for range rng.IntN(30) {
			doc.WriteString(pieces[rng.IntN(len(pieces))] + "\n")
		}
		buf.SetText([]byte(doc.String()))
		params := text.Parameters{PxPerEm: fixed.I(14), MaxWidth: 120, Alignment: text.Alignment(seed % 3)}
		tl := NewTextLayout(buf)
		tl.Layout(shaper, &params, 4, wrap)
		for step := range 40 {
			// Several edits may come between two layouts.
			for range 1 + rng.IntN(2) {
				start := rng.IntN(buf.Len() + 1)
				end := start
				if rng.IntN(2) == 0 {
					end = min(start+rng.IntN(12), buf.Len())
				}
				buf.Replace(start, end, pieces[rng.IntN(len(pieces))])
			}
			if rng.IntN(10) == 0 {
				buf.Replace(0, buf.Len(), "")
			}
			if folding && rng.IntN(4) == 0 {
				first := 1 + rng.IntN(8)
				tl.SetFolds([]FoldRange{{first, first + rng.IntN(5)}, {first + 6, first + 7}})
			}
			if rng.IntN(15) == 0 {
				params.MaxWidth = 80 + rng.IntN(80)
			}
			dims := tl.Layout(shaper, &params, 4, wrap)

			fresh := NewTextLayout(buf)
			fresh.SetFolds(tl.Folds())
			if want := fresh.Layout(shaper, &params, 4, wrap); dims != want {
				t.Fatalf("seed %d step %d: dimensions = %v, want %v", seed, step, dims, want)
			}
			if len(tl.paragraphs) != len(fresh.paragraphs) || !slices.Equal(tl.paragraphs, fresh.paragraphs) {
				t.Fatalf("seed %d step %d: kept paragraphs differ", seed, step)
			}
			if !reflect.DeepEqual(tl.Lines, fresh.Lines) {
				t.Fatalf("seed %d step %d: lines differ\n got %v\nwant %v", seed, step, tl.Lines, fresh.Lines)
			}
			if !slices.Equal(tl.Paragraphs, fresh.Paragraphs) {
				t.Fatalf("seed %d step %d: paragraphs differ\n got %v\nwant %v", seed, step, tl.Paragraphs, fresh.Paragraphs)
			}
			if !slices.Equal(tl.Graphemes, fresh.Graphemes) {
				t.Fatalf("seed %d step %d: graphemes differ\n got %v\nwant %v", seed, step, tl.Graphemes, fresh.Graphemes)
			}
			checkLookups(t, &tl, rng)
		}
	}
}

// New folds lay out the same text again.
func TestFoldsOfUnchangedText(t *testing.T) {
	for _, doc := range []string{"", "a", "a\n", "a\nb\nc"} {
		buf := buffer.NewTextSource()
		buf.SetText([]byte(doc))
		shaper := text.NewShaper()
		params := text.Parameters{PxPerEm: fixed.I(14), MaxWidth: 400}
		tl := NewTextLayout(buf)
		tl.Layout(shaper, &params, 4, false)
		lines, graphemes := len(tl.Lines), slices.Clone(tl.Graphemes)
		for last := 1; last < 4; last++ {
			tl.SetFolds([]FoldRange{{1, last}})
			tl.Layout(shaper, &params, 4, false)
			if len(tl.Lines) != lines || len(tl.Paragraphs) != lines || !slices.Equal(tl.Graphemes, graphemes) {
				t.Errorf("%q: %d lines, %d paragraphs, graphemes %v; want %d lines and %v",
					doc, len(tl.Lines), len(tl.Paragraphs), tl.Graphemes, lines, graphemes)
			}
		}
	}
}

// BenchmarkEdit changes a source of 50,000 lines near its start.
func BenchmarkEdit(b *testing.B) {
	for name, texts := range map[string][2]string{"replace": {"x", "y"}, "insert": {"x", ""}, "newline": {"\n", ""}} {
		b.Run(name, func(b *testing.B) {
			buf := buffer.NewTextSource()
			buf.SetText([]byte("ab\n" + strings.Repeat("    mov rax, rbx\n", 50_000)))
			shaper := text.NewShaper()
			params := text.Parameters{PxPerEm: fixed.I(14), MaxWidth: 1000}
			tl := NewTextLayout(buf)
			tl.Layout(shaper, &params, 4, false)
			end := 1
			for i := 0; b.Loop(); i++ {
				buf.Replace(1, end, texts[i%2])
				end = 1 + len(texts[i%2])
				tl.Layout(shaper, &params, 4, false)
			}
		})
	}
}
