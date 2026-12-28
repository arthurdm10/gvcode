package layout

import (
	"cmp"
	"slices"

	"gioui.org/text"
)

// FoldRange hides the paragraphs First to Last, both included and counted from
// zero. The paragraph before First stays visible as the header of the fold, so
// First is at least 1. Ranges may nest.
type FoldRange struct {
	First, Last int
}

// Header returns the paragraph that stays visible above the hidden ones.
func (f FoldRange) Header() int { return f.First - 1 }

// Contains reports whether the fold hides paragraph.
func (f FoldRange) Contains(paragraph int) bool {
	return f.First <= paragraph && paragraph <= f.Last
}

// SetFolds replaces the folded ranges, ignoring invalid and repeated ones. The
// next Layout applies them. It reports whether anything changed.
func (tl *TextLayout) SetFolds(folds []FoldRange) bool {
	next := make([]FoldRange, 0, len(folds))
	for _, f := range folds {
		if f.First >= 1 && f.Last >= f.First {
			next = append(next, f)
		}
	}
	slices.SortFunc(next, func(a, b FoldRange) int {
		return cmp.Or(cmp.Compare(a.First, b.First), cmp.Compare(b.Last, a.Last))
	})
	next = slices.Compact(next)
	if slices.Equal(next, tl.folds) {
		return false
	}
	tl.folds = next
	tl.foldsChanged = true
	return true
}

// Folds returns the folded ranges, sorted by First. The caller must not modify
// them.
func (tl *TextLayout) Folds() []FoldRange { return tl.folds }

// followEdit moves the folds along with the lines that changed between two
// layouts of old and next paragraphs, of which head at the start and tail at the
// end have the same text. A fold grows or shrinks with an edit inside it, and is
// dropped when the edit crosses one of its ends.
func (tl *TextLayout) followEdit(old, next, head, tail int) {
	delta := next - old
	// New folds already count the lines as they are now.
	if len(tl.folds) == 0 || tl.foldsChanged || delta == 0 || old == 0 {
		return
	}
	tail = min(tail, min(old, next)-head)
	// Old paragraphs from head up to end were replaced.
	end := old - tail

	kept := make([]FoldRange, 0, len(tl.folds))
	for _, f := range tl.folds {
		switch {
		case head > f.Last:
		case end <= f.Header():
			f.First += delta
			f.Last += delta
		case head >= f.First && end <= f.Last+1:
			f.Last += delta
		default:
			continue
		}
		if f.Last >= f.First {
			kept = append(kept, f)
		}
	}
	tl.folds = kept
}

// hideFolded marks the screen lines of folded paragraphs. It reports whether it
// hid or showed one that is not from start up to end, which are new.
func (tl *TextLayout) hideFolded(start, end int) bool {
	changed := false
	paragraph, next, hiddenTo := 0, 0, -1
	for i := range tl.Lines {
		for next < len(tl.folds) && tl.folds[next].First <= paragraph {
			hiddenTo = max(hiddenTo, tl.folds[next].Last)
			next++
		}
		line := &tl.Lines[i]
		hidden := paragraph <= hiddenTo
		if hidden != line.Hidden && (i < start || i >= end) {
			changed = true
		}
		line.Hidden = hidden
		if n := len(line.Glyphs); n > 0 && line.Glyphs[n-1].Flags&text.FlagParagraphBreak != 0 {
			paragraph++
		}
	}
	return changed
}

// LineHidden reports whether the screen line is folded away.
func (tl *TextLayout) LineHidden(line int) bool {
	return line >= 0 && line < len(tl.Lines) && tl.Lines[line].Hidden
}

// VisibleLine returns the screen line closest to line, in the direction of
// step, that is not folded away. It returns -1 if there is none.
func (tl *TextLayout) VisibleLine(line, step int) int {
	for ; line >= 0 && line < len(tl.Lines); line += step {
		if !tl.Lines[line].Hidden {
			return line
		}
	}
	return -1
}
