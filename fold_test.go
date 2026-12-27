package gvcode

import (
	"image"
	"slices"
	"testing"

	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/textview"
)

const foldDoc = "one\ntwo\nthree\nfour\nfive"

// newFoldedEditor folds "three" and "four" under "two".
func newFoldedEditor(t *testing.T, last int) *Editor {
	t.Helper()
	e := &Editor{}
	e.WithOptions(WithTextSize(unit.Sp(14)))
	e.SetText(foldDoc)
	e.text.Layout(layout.Context{Constraints: layout.Exact(image.Pt(400, 300))}, text.NewShaper())
	e.text.SetFolds([]textview.FoldRange{{First: 2, Last: last}})
	return e
}

func wantFolds(t *testing.T, e *Editor, want ...textview.FoldRange) {
	t.Helper()
	if got := e.text.Folds(); !slices.Equal(got, want) {
		t.Fatalf("folds = %v, want %v", got, want)
	}
}

func wantCaret(t *testing.T, e *Editor, line, col int) {
	t.Helper()
	if l, c := e.CaretPos(); l != line || c != col {
		t.Fatalf("caret = %d:%d, want %d:%d", l, c, line, col)
	}
}

func TestCaretStepsOverFold(t *testing.T) {
	e := newFoldedEditor(t, 3)
	e.SetCaret(5, 5) // "t|wo"
	e.text.MoveLines(1, textview.SelectionClear)
	wantCaret(t, e, 4, 1)
	e.text.MoveLines(-1, textview.SelectionClear)
	wantCaret(t, e, 1, 1)

	e.SetCaret(7, 7) // end of "two"
	e.text.MoveCaret(1, 1)
	e.text.SkipFold(1, textview.SelectionClear)
	wantCaret(t, e, 4, 0)
	e.text.MoveCaret(-1, -1)
	e.text.SkipFold(-1, textview.SelectionClear)
	wantCaret(t, e, 1, 3)
	if e.text.RevealCaret() {
		t.Fatal("moving over a fold opened it")
	}
}

func TestCaretStaysAboveFoldAtEnd(t *testing.T) {
	e := newFoldedEditor(t, 4)
	e.SetCaret(7, 7)
	e.text.MoveLines(1, textview.SelectionClear)
	wantCaret(t, e, 1, 3)
	e.text.MoveCaret(1, 1)
	e.text.SkipFold(1, textview.SelectionClear)
	wantCaret(t, e, 1, 3)
	e.text.MoveCoord(image.Pt(10, 280)) // below the text
	wantCaret(t, e, 1, 3)
}

func TestDeleteAtHeaderKeepsFoldedText(t *testing.T) {
	e := newFoldedEditor(t, 3)
	e.SetCaret(7, 7)
	e.Delete(1)
	if got, want := e.Text(), "one\ntwothree\nfour\nfive"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestJumpIntoFoldOpensIt(t *testing.T) {
	e := newFoldedEditor(t, 3)
	e.SetCaret(9, 9)
	if !e.text.RevealCaret() {
		t.Fatal("RevealCaret found no fold")
	}
	wantFolds(t, e)
	wantCaret(t, e, 2, 1)
}

func TestLeaveFoldsMovesCaretToHeader(t *testing.T) {
	e := newFoldedEditor(t, 3)
	e.SetCaret(9, 9)
	e.text.LeaveFolds()
	wantCaret(t, e, 1, 3)
	wantFolds(t, e, textview.FoldRange{First: 2, Last: 3})
}

func TestFoldFollowsUndoAndRedo(t *testing.T) {
	e := newFoldedEditor(t, 3)
	e.SetCaret(0, 0)
	e.Insert("zero\n")
	wantFolds(t, e, textview.FoldRange{First: 3, Last: 4})
	e.undo()
	wantFolds(t, e, textview.FoldRange{First: 2, Last: 3})
	e.redo()
	wantFolds(t, e, textview.FoldRange{First: 3, Last: 4})
	e.SetText("other\ntext\nhere\nnow")
	wantFolds(t, e)
}
