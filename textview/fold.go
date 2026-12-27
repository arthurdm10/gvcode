package textview

import (
	"math"
	"slices"

	lt "github.com/oligo/gvcode/internal/layout"
)

// FoldRange is a range of folded paragraphs. See TextView.SetFolds.
type FoldRange = lt.FoldRange

// SetFolds replaces the folded ranges. Folds follow later edits, and SetText
// removes them. A caret inside a fold opens it on the next frame; call
// LeaveFolds afterwards to move the caret out instead.
func (e *TextView) SetFolds(folds []FoldRange) {
	if e.layouter.SetFolds(folds) {
		e.invalidate()
	}
}

// Folds returns the folded ranges as they are after the latest edit, sorted by
// First. The caller must not modify them.
func (e *TextView) Folds() []FoldRange {
	if len(e.layouter.Folds()) > 0 {
		e.makeValid()
	}
	return e.layouter.Folds()
}

// RevealLine opens every fold that hides the zero-based paragraph line. It
// reports whether there was one.
func (e *TextView) RevealLine(line int) bool {
	folds := e.Folds()
	if !slices.ContainsFunc(folds, func(f FoldRange) bool { return f.Contains(line) }) {
		return false
	}
	e.SetFolds(slices.DeleteFunc(slices.Clone(folds), func(f FoldRange) bool { return f.Contains(line) }))
	return true
}

// RevealCaret opens every fold that hides an end of the selection. It reports
// whether there was one.
func (e *TextView) RevealCaret() bool {
	if len(e.Folds()) == 0 {
		return false
	}
	start, _ := e.FindParagraph(e.caret.start)
	end, _ := e.FindParagraph(e.caret.end)
	revealed := e.RevealLine(start)
	return e.RevealLine(end) || revealed
}

// LeaveFolds moves a caret that is inside a fold to the end of the fold's
// header and clears the selection.
func (e *TextView) LeaveFolds() {
	if len(e.Folds()) == 0 {
		return
	}
	for _, runeOff := range []int{e.caret.start, e.caret.end} {
		if line := e.closestToRune(runeOff).LineCol.Line; e.layouter.LineHidden(line) {
			e.caret.start = e.headerEnd(line)
			e.caret.xoff = 0
			e.ClearSelection()
			return
		}
	}
}

// headerEnd returns the end of the last visible screen line above line.
func (e *TextView) headerEnd(line int) int {
	header := e.layouter.VisibleLine(line, -1)
	return e.closestToLineCol(header, math.MaxInt).Runes
}

// SkipFold moves a caret that a movement left inside a fold out of it: below the
// fold when direction is positive, else to the end of its header. Below a fold
// that reaches the end of the text there is nothing, so the caret goes back to
// the header. It is not part of MoveCaret, because deleting uses that too and
// would then delete the whole fold.
func (e *TextView) SkipFold(direction int, selAct SelectionAction) {
	if len(e.Folds()) == 0 {
		return
	}
	line := e.closestToRune(e.caret.start).LineCol.Line
	if !e.layouter.LineHidden(line) {
		return
	}
	next := -1
	if direction > 0 {
		next = e.layouter.VisibleLine(line, 1)
	}
	if next >= 0 {
		e.caret.start = e.closestToLineCol(next, 0).Runes
	} else {
		e.caret.start = e.headerEnd(line)
	}
	e.updateSelection(selAct)
}

// lineAway returns the screen line that is distance visible lines below line, or
// above it when distance is negative.
func (e *TextView) lineAway(line, distance int) int {
	if len(e.Folds()) == 0 {
		return line + distance
	}
	step := 1
	if distance < 0 {
		step = -1
	}
	for ; distance != 0; distance -= step {
		next := e.layouter.VisibleLine(line+step, step)
		if next < 0 {
			break
		}
		line = next
	}
	return line
}
