package textview

import (
	"bytes"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oligo/gvcode/internal/buffer"
)

const (
	// defaultWordSeperators defines a default set of word seperators. It is
	// used when no custom word seperators are set.
	defaultWordSeperators = "`~!@#$%^&*()-=+[{]}\\|;:'\",.<>/?"
)

// IsWordSeperator check r to see if it is a word seperator. A word seperator
// set the boundary when navigating by words, or deleting by words.
// TODO: does it make sence to use unicode space definition here?
func (e *TextView) IsWordSeperator(r rune) bool {
	seperators := e.WordSeperators

	if e.WordSeperators == "" {
		seperators = defaultWordSeperators
	}

	return strings.ContainsRune(seperators, r) || unicode.IsSpace(r)

}

// MoveWord moves the caret to the next few words in the specified direction.
// Positive is forward, negative is backward.
// The final caret position will be aligned to a grapheme cluster boundary.
func (e *TextView) MoveWords(distance int, selAct SelectionAction) {
	// split the distance information into constituent parts to be
	// used independently.
	words, direction := distance, 1
	if distance < 0 {
		words, direction = distance*-1, -1
	}
	// atEnd if caret is at either side of the buffer.
	caret := e.closestToRune(e.caret.start)
	atEnd := func() bool {
		return caret.Runes == 0 || caret.Runes == e.Len()
	}
	// next returns the appropriate rune given the direction.
	next := func() (r rune) {
		if direction < 0 {
			r, _ = e.src.ReadRuneAt(caret.Runes - 1)
		} else {
			r, _ = e.src.ReadRuneAt(caret.Runes)
		}
		return r
	}
	for ii := 0; ii < words; ii++ {
		for r := next(); e.IsWordSeperator(r) && !atEnd(); r = next() {
			e.MoveCaret(direction, 0)
			caret = e.closestToRune(e.caret.start)
		}
		e.MoveCaret(direction, 0)
		caret = e.closestToRune(e.caret.start)
		for r := next(); !e.IsWordSeperator(r) && !atEnd(); r = next() {
			e.MoveCaret(direction, 0)
			caret = e.closestToRune(e.caret.start)
		}
	}
	e.updateSelection(selAct)
	e.clampCursorToGraphemes()
}

// readBySeperator reads in the specified direction from caretOff until the seperator returns false.
// It returns the read text.
func (e *TextView) readBySeperator(direction int, caretOff int, seperator func(r rune) bool) []rune {
	buf := make([]rune, 0)
	for {
		if caretOff < 0 || caretOff > e.src.Len() {
			break
		}

		r, err := e.src.ReadRuneAt(caretOff)
		if seperator(r) || err != nil {
			break
		}

		if direction < 0 {
			buf = slices.Insert(buf, 0, r)
			caretOff--
		} else {
			buf = append(buf, r)
			caretOff++
		}
	}

	return buf
}

// ReadWord tries to read one word nearby the caret, returning the word if there's one,
// and the offset of the caret in the word.
//
// The word boundary is checked using the word boundary characters or just spaces.
func (e *TextView) ReadWord(bySpace bool) (string, int) {
	caret := max(e.caret.start, e.caret.end)
	buf := make([]rune, 0)

	seperator := func(r rune) bool {
		if bySpace {
			return unicode.IsSpace(r)
		}
		return e.IsWordSeperator(r)
	}

	left := e.readBySeperator(-1, caret-1, seperator)
	buf = append(buf, left...)
	right := e.readBySeperator(1, caret, seperator)
	buf = append(buf, right...)

	return string(buf), len(left)
}

// WordBoundariesAt returns the start and end rune offsets of the word at the given caret position.
// If caret is on a word separator, start and end will both equal caret (empty word).
// The bySpace parameter controls whether only spaces are considered separators (true) or
// custom word separators are used (false).
func (e *TextView) WordBoundariesAt(caret int, bySpace bool) (start, end int) {
	separator := func(r rune) bool {
		if bySpace {
			return unicode.IsSpace(r)
		}
		return e.IsWordSeperator(r)
	}

	// Read leftwards from caret-1
	left := e.readBySeperator(-1, caret-1, separator)
	// Read rightwards from caret
	right := e.readBySeperator(1, caret, separator)

	start = caret - len(left)
	end = caret + len(right)
	return start, end
}

// FindAllWordOccurrences returns the start and end rune offsets of all occurrences of the word
// spanning from start to end (exclusive). The bySpace parameter controls whether only spaces
// are considered separators (true) or custom word separators are used (false).
func (e *TextView) FindAllWordOccurrences(start, end int, bySpace bool) [][2]int {
	if start >= end {
		return nil
	}
	separator := e.IsWordSeperator
	if bySpace {
		separator = unicode.IsSpace
	}
	return e.findAll(start, end, func(before, after []byte) bool {
		prev, prevSize := utf8.DecodeLastRune(before)
		next, nextSize := utf8.DecodeRune(after)
		return (prevSize == 0 || separator(prev)) && (nextSize == 0 || separator(next))
	})
}

// FindAllTextOccurrences returns the start and end rune offsets of all occurrences of the text
// spanning from start to end (exclusive). It matches exact rune sequences regardless of word
// boundaries, and occurrences do not overlap.
func (e *TextView) FindAllTextOccurrences(start, end int) [][2]int {
	if start == end {
		return nil
	}
	if start > end {
		start, end = end, start
	}
	return e.findAll(start, end, func(_, _ []byte) bool { return true })
}

// findAll returns the rune ranges of the places where the text between the runes
// start and end occurs and accept agrees with what is before and after it. It
// searches a copy of the text, as reading single runes from the source is slow.
func (e *TextView) findAll(start, end int, accept func(before, after []byte) bool) [][2]int {
	if start < 0 || end > e.src.Len() {
		return nil
	}
	text := buffer.NewReader(e.src).ReadAll(nil)
	target := text[e.src.RuneOffset(start):e.src.RuneOffset(end)]

	var occurrences [][2]int
	at, runes := 0, 0 // the same position in bytes and in runes
	for {
		i := bytes.Index(text[at:], target)
		if i < 0 {
			return occurrences
		}
		runes += utf8.RuneCount(text[at : at+i])
		at += i
		size, length := len(target), end-start
		if accept(text[:at], text[at+size:]) {
			occurrences = append(occurrences, [2]int{runes, runes + length})
		}
		at += size
		runes += length
	}
}

// ReadUntil reads in the specified direction from the current caret position until the
// seperator returns false. It returns the read text.
func (e *TextView) ReadUntil(direction int, seperator func(r rune) bool) string {
	caret := max(e.caret.start, e.caret.end)
	var buf []rune

	if direction <= 0 {
		buf = e.readBySeperator(direction, caret-1, seperator)
	} else {
		buf = e.readBySeperator(1, caret, seperator)
	}

	return string(buf)
}
