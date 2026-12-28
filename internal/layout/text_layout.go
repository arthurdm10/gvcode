package layout

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"
	"sort"
	"strings"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/text"
	"github.com/go-text/typesetting/segmenter"
	"github.com/oligo/gvcode/internal/buffer"
	"golang.org/x/image/math/fixed"
)

// paragraphLayout is what Layout keeps of a paragraph of the source.
type paragraphLayout struct {
	size  int // in bytes
	runes int
	lines int // screen lines
}

// cachedPositions are the caret positions on screen line number-1. Without a
// number the slot is unused.
type cachedPositions struct {
	number    int
	positions []CombinedPos
}

type TextLayout struct {
	src        buffer.TextSource
	params     text.Parameters
	spaceGlyph text.Glyph
	wrapper    lineWrapper
	seg        segmenter.Segmenter
	shaper     *text.Shaper
	// text is the source as last laid out, and paragraphs are its parts.
	text       []byte
	paragraphs []paragraphLayout
	nextText   []byte
	tabWidth   int
	wrapLine   bool
	folds      []FoldRange
	// foldsChanged is set until the next Layout applies new folds.
	foldsChanged bool

	// linePos caches the caret positions of a few screen lines: line i in slot
	// i%len(linePos), so that neighbours do not replace each other. Those of a
	// whole document would take more memory than all else.
	linePos [16]cachedPositions
	// positions is the list that indexGlyphs appends to.
	positions []CombinedPos

	// lines contain metadata about the size and position of each line of
	// text on the screen.
	Lines []Line
	// Paragraphs contain size and position of each paragraph of text on the screen.
	Paragraphs []Paragraph
	// Graphemes tracks the indices of grapheme cluster boundaries within text source.
	Graphemes []int
	// bounds is the logical bounding box of the text.
	bounds image.Rectangle
	// baseline tracks the location of the first line's baseline.
	baseline int
}

func NewTextLayout(src buffer.TextSource) TextLayout {
	return TextLayout{src: src}
}

// Calculate line height. Maybe there's a better way?
func (tl *TextLayout) calcLineHeight(params *text.Parameters) fixed.Int26_6 {
	lineHeight := params.LineHeight
	// align with how text.Shaper handles default value of params.LineHeight.
	if lineHeight == 0 {
		lineHeight = params.PxPerEm
	}
	lineHeightScale := params.LineHeightScale
	// align with how text.Shaper handles default value of tv.params.LineHeightScale.
	if lineHeightScale == 0 {
		lineHeightScale = 1.2
	}

	return floatToFixed(fixedToFloat(lineHeight) * lineHeightScale)
}

// commonPrefix returns how many bytes a and b start with in common.
func commonPrefix(a, b []byte) int {
	const chunk = 4096
	n, i := min(len(a), len(b)), 0
	for i+chunk <= n && bytes.Equal(a[i:i+chunk], b[i:i+chunk]) {
		i += chunk
	}
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// commonSuffix returns how many bytes a and b end with in common.
func commonSuffix(a, b []byte) int {
	const chunk = 4096
	n, i := min(len(a), len(b)), 0
	for i+chunk <= n && bytes.Equal(a[len(a)-i-chunk:len(a)-i], b[len(b)-i-chunk:len(b)-i]) {
		i += chunk
	}
	for i < n && a[len(a)-1-i] == b[len(b)-1-i] {
		i++
	}
	return i
}

// extent is a run of paragraphs, measured in each unit.
type extent struct {
	paragraphs, bytes, runes, lines int
}

func (e *extent) add(p paragraphLayout) {
	e.paragraphs++
	e.bytes += p.size
	e.runes += p.runes
	e.lines += p.lines
}

// unchanged returns the paragraphs at the start and at the end of the last
// layout that next still has. sameHead counts those at the start with the same
// text, which may be one more: the last paragraph is laid out differently.
func (tl *TextLayout) unchanged(next []byte) (head, tail extent, sameHead int) {
	old := tl.text
	prefix := commonPrefix(old, next)
	for _, p := range tl.paragraphs {
		end := head.bytes + p.size
		if end > prefix {
			break
		}
		if (end == len(old)) != (end == len(next)) {
			if end > 0 && old[end-1] == '\n' {
				sameHead = 1
			}
			break
		}
		head.add(p)
	}
	sameHead += head.paragraphs
	if head.paragraphs == len(tl.paragraphs) || len(old) == 0 || len(next) == 0 {
		return head, tail, sameHead
	}

	suffix := commonSuffix(old[head.bytes:], next[head.bytes:])
	for i := len(tl.paragraphs) - 1; i >= head.paragraphs; i-- {
		size := tail.bytes + tl.paragraphs[i].size
		if size > suffix {
			break
		}
		// The paragraph must start one in next too.
		if at := len(next) - size; at > 0 && next[at-1] != '\n' {
			break
		}
		tail.add(tl.paragraphs[i])
	}
	return head, tail, sameHead
}

// Layout lays out the source. When only the text changed since the last call, it
// lays out the paragraphs that differ and moves those after them.
func (tl *TextLayout) Layout(shaper *text.Shaper, params *text.Parameters, tabWidth int, wrapLine bool) layout.Dimensions {
	valid := shaper != nil && tl.shaper == shaper && tl.sameParams(params, wrapLine) && tl.tabWidth == tabWidth && tl.wrapLine == wrapLine
	tl.shaper = shaper
	tl.params = *params
	tl.tabWidth = tabWidth
	tl.wrapLine = wrapLine
	for i := range tl.linePos {
		tl.linePos[i].number = 0
	}

	if shaper == nil {
		tl.fakeLayout()
		return layout.Dimensions{}
	}

	next := buffer.NewReader(tl.src).ReadAll(tl.nextText)
	head, tail, sameHead := tl.unchanged(next)
	oldCount := len(tl.paragraphs)
	sameText := valid && oldCount > 0 && head.paragraphs == oldCount
	if sameText && !tl.foldsChanged {
		tl.nextText = next
		return tl.dimensions()
	}
	if !valid {
		tl.clear()
	}
	// Folds follow the text, whatever else changed.
	sameTail := tail.paragraphs
	if !valid {
		head, tail = extent{}, extent{}
	}

	var mid newParagraphs
	if !sameText {
		mid = tl.layoutParagraphs(next[head.bytes:len(next)-tail.bytes], tail.paragraphs == 0, head.runes)
	}
	oldMid := extent{
		paragraphs: len(tl.paragraphs) - head.paragraphs - tail.paragraphs,
		lines:      len(tl.Lines) - head.lines - tail.lines,
	}
	oldTailRunes := 0
	if tail.lines > 0 {
		oldTailRunes = tl.Lines[head.lines+oldMid.lines].RuneOff
	}
	tailRunes := head.runes + mid.extent.runes
	if !sameText {
		tl.spliceGraphemes(mid.graphemes, head.runes, oldTailRunes, tailRunes, tail.lines > 0)
	}
	tl.paragraphs = slices.Replace(tl.paragraphs, head.paragraphs, head.paragraphs+oldMid.paragraphs, mid.paragraphs...)
	tl.Lines = slices.Replace(tl.Lines, head.lines, head.lines+oldMid.lines, mid.lines...)
	tl.text, tl.nextText = next, tl.text

	tailLine := head.lines + mid.extent.lines
	tl.calculateXOffsets(head.lines, tailLine, head.runes)
	if tailRunes != oldTailRunes {
		for i := tailLine; i < len(tl.Lines); i++ {
			tl.Lines[i].RuneOff += tailRunes - oldTailRunes
		}
	}

	refold := false // lines that did not change appear or disappear
	if len(tl.folds) > 0 || tl.foldsChanged {
		tl.followEdit(oldCount, len(tl.paragraphs), sameHead, sameTail)
		refold = tl.hideFolded(head.lines, tailLine)
	}
	tl.foldsChanged = false
	if sameText && !refold {
		return tl.dimensions()
	}

	moved := 0 // how far the lines after the edit move down
	if refold {
		tl.calculateYOffsets(0, len(tl.Lines))
	} else {
		tl.calculateYOffsets(head.lines, tailLine)
		if tail.lines > 0 {
			moved = tl.lineY(tailLine) - tl.Lines[tailLine].YOff
		}
		if moved != 0 {
			for i := tailLine; i < len(tl.Lines); i++ {
				tl.Lines[i].adjustYOff(tl.Lines[i].YOff + moved)
			}
		}
	}

	if refold {
		tl.Paragraphs = appendParagraphs(tl.Paragraphs[:0], tl.Lines)
	} else {
		// Each paragraph but the last is one here as well.
		end := head.paragraphs + oldMid.paragraphs
		if tail.paragraphs == 0 {
			end = len(tl.Paragraphs)
		}
		changed := appendParagraphs(nil, tl.Lines[head.lines:tailLine])
		tl.Paragraphs = slices.Replace(tl.Paragraphs, head.paragraphs, end, changed...)
		for i := head.paragraphs + len(changed); i < len(tl.Paragraphs); i++ {
			p := &tl.Paragraphs[i]
			p.RuneOff += tailRunes - oldTailRunes
			p.StartY += moved
			p.EndY += moved
		}
	}

	tl.bounds = image.Rectangle{}
	tl.baseline = 0
	for _, line := range tl.Lines {
		if !line.Hidden {
			tl.updateBounds(line)
		}
	}
	return tl.dimensions()
}

// sameParams reports whether params lay the text out as the last ones did. The
// width does not matter for lines that are not wrapped and start at the left edge.
func (tl *TextLayout) sameParams(params *text.Parameters, wrapLine bool) bool {
	next := *params
	if !wrapLine && next.Alignment == text.Start && next.Locale.Direction == system.LTR {
		next.MinWidth, next.MaxWidth = tl.params.MinWidth, tl.params.MaxWidth
	}
	return tl.params == next
}

func (tl *TextLayout) dimensions() layout.Dimensions {
	dims := layout.Dimensions{Size: tl.bounds.Size()}
	dims.Baseline = dims.Size.Y - tl.baseline
	return dims
}

// clear forgets the last layout. The storage is kept, but not what it refers to.
func (tl *TextLayout) clear() {
	clear(tl.Lines)
	tl.Lines = tl.Lines[:0]
	tl.Paragraphs = tl.Paragraphs[:0]
	tl.Graphemes = tl.Graphemes[:0]
	tl.paragraphs = tl.paragraphs[:0]
	tl.text = tl.text[:0]
	tl.bounds = image.Rectangle{}
	tl.baseline = 0
}

// newParagraphs are paragraphs that were just laid out.
type newParagraphs struct {
	extent     extent
	paragraphs []paragraphLayout
	lines      []Line
	graphemes  []int // offsets in the document
}

// layoutParagraphs lays out the paragraphs of src, which starts at runeOffset.
// toEnd is set if the document ends with src.
func (tl *TextLayout) layoutParagraphs(src []byte, toEnd bool, runeOffset int) newParagraphs {
	var out newParagraphs
	if len(src) == 0 && !toEnd {
		return out
	}
	tl.spaceGlyph, _ = tl.shapeRune(tl.shaper, tl.params, '\u0020')
	shaped := map[string][]text.Glyph{} // sources repeat lines
	for {
		size := bytes.IndexByte(src, '\n') + 1
		if size == 0 {
			size = len(src)
		}
		paragraph := string(src[:size])
		src = src[size:]
		last := toEnd && len(src) == 0

		runes := []rune(paragraph)
		for _, offset := range tl.graphemeOffsets(runes) {
			offset += runeOffset + out.extent.runes
			if len(out.graphemes) == 0 || out.graphemes[len(out.graphemes)-1] != offset {
				out.graphemes = append(out.graphemes, offset)
			}
		}
		lines := tl.layoutParagraph(shaped, paragraph, runes)
		if strings.HasSuffix(paragraph, "\n") && len(lines) > 0 && !last {
			lines = lines[:len(lines)-1]
		}
		p := paragraphLayout{size: size, runes: len(runes), lines: len(lines)}
		out.lines = append(out.lines, lines...)
		out.paragraphs = append(out.paragraphs, p)
		out.extent.add(p)
		if len(src) == 0 {
			return out
		}
	}
}

func (tl *TextLayout) layoutParagraph(shaped map[string][]text.Glyph, paragraph string, runes []rune) []Line {
	params := tl.params
	maxWidth := params.MaxWidth
	params.MaxWidth = 1e6
	if !tl.wrapLine {
		maxWidth = params.MaxWidth
	}
	glyphs, ok := shaped[paragraph]
	if !ok {
		tl.shaper.LayoutString(params, paragraph)
		for {
			glyph, ok := tl.shaper.NextGlyph()
			if !ok {
				break
			}
			glyphs = append(glyphs, glyph)
		}
		shaped[paragraph] = glyphs
	}
	return tl.wrapper.WrapParagraph(slices.Values(glyphs), runes, maxWidth, tl.tabWidth, &tl.spaceGlyph)
}

// spliceGraphemes puts the boundaries mid of the new paragraphs, which start at
// rune start, in place of those up to rune oldTail, and moves the boundaries
// from there on to newTail. Neighbouring paragraphs share a boundary.
func (tl *TextLayout) spliceGraphemes(mid []int, start, oldTail, newTail int, hasTail bool) {
	from, _ := slices.BinarySearch(tl.Graphemes, start)
	to := len(tl.Graphemes)
	if hasTail {
		to, _ = slices.BinarySearch(tl.Graphemes, oldTail)
		if len(mid) > 0 {
			mid = mid[:len(mid)-1] // the tail starts with it
		}
	}
	tl.Graphemes = slices.Replace(tl.Graphemes, from, to, mid...)
	if moved := newTail - oldTail; moved != 0 {
		for i := from + len(mid); i < len(tl.Graphemes); i++ {
			tl.Graphemes[i] += moved
		}
	}
}

// fakeLayout makes up a layout for a text that has no shaper yet: one line with
// a glyph without a size for each rune, enough to place the caret by runes.
func (tl *TextLayout) fakeLayout() {
	tl.clear()
	if n := tl.src.Len(); n > 0 {
		glyph := &text.Glyph{Runes: 1, Flags: text.FlagClusterBreak}
		tl.Lines = append(tl.Lines, Line{Runes: n, Glyphs: slices.Repeat([]*text.Glyph{glyph}, n)})
	}

	var graphemeReader graphemeReader
	graphemeReader.SetSource(tl.src)

	for g := graphemeReader.Graphemes(); len(g) > 0; g = graphemeReader.Graphemes() {
		if len(tl.Graphemes) > 0 && g[0] == tl.Graphemes[len(tl.Graphemes)-1] {
			g = g[1:]
		}
		tl.Graphemes = append(tl.Graphemes, g...)
	}
}

// lineY returns the baseline of screen line i, which follows from the line above.
func (tl *TextLayout) lineY(i int) int {
	if i == 0 {
		// Keep the first baseline far enough from the top to avoid clipping.
		return tl.Lines[0].Ascent.Ceil()
	}
	y := tl.Lines[i-1].YOff
	if !tl.Lines[i].Hidden {
		y += tl.calcLineHeight(&tl.params).Round()
	}
	return y
}

func (tl *TextLayout) calculateYOffsets(start, end int) {
	for i := start; i < end; i++ {
		tl.Lines[i].adjustYOff(tl.lineY(i))
	}
}

func (tl *TextLayout) calculateXOffsets(start, end, runeOff int) {
	for i := start; i < end; i++ {
		line := &tl.Lines[i]
		alignOff := tl.params.Alignment.Align(tl.params.Locale.Direction, line.Width, tl.params.MaxWidth)
		line.recompute(alignOff, runeOff)
		runeOff += line.Runes
	}
}

func (tl *TextLayout) shapeRune(shaper *text.Shaper, params text.Parameters, r rune) (text.Glyph, error) {
	shaper.LayoutString(params, string(r))
	glyph, ok := shaper.NextGlyph()
	if !ok {
		return text.Glyph{}, fmt.Errorf("shaper.LayoutString failed for rune: %s", string(r))
	}

	return glyph, nil
}

func (tl *TextLayout) graphemeOffsets(paragraph []rune) []int {
	if len(paragraph) == 0 {
		return nil
	}

	offsets := []int{0}
	tl.seg.Init(paragraph)
	iter := tl.seg.GraphemeIterator()
	for iter.Next() {
		grapheme := iter.Grapheme()
		offsets = append(offsets, grapheme.Offset+len(grapheme.Text))
	}
	return offsets
}

func (tl *TextLayout) updateBounds(line Line) {
	logicalBounds := line.bounds()
	if tl.bounds == (image.Rectangle{}) {
		tl.baseline = int(line.YOff)
		tl.bounds = logicalBounds
	} else {
		tl.bounds.Min.X = min(tl.bounds.Min.X, logicalBounds.Min.X)
		tl.bounds.Min.Y = min(tl.bounds.Min.Y, logicalBounds.Min.Y)
		tl.bounds.Max.X = max(tl.bounds.Max.X, logicalBounds.Max.X)
		tl.bounds.Max.Y = max(tl.bounds.Max.Y, logicalBounds.Max.Y)
	}
}

// appendParagraphs appends the paragraphs that lines make up to dst.
func appendParagraphs(dst []Paragraph, lines []Line) []Paragraph {
	rng := Paragraph{}
	for _, l := range lines {
		if rng.Add(l) {
			dst = append(dst, rng)
			rng = Paragraph{}
		}
	}
	if rng != (Paragraph{}) {
		dst = append(dst, rng)
	}
	return dst
}

func (tl *TextLayout) insertPosition(pos CombinedPos) {
	if last := len(tl.positions) - 1; last >= 0 && replaces(pos, tl.positions[last]) {
		tl.positions[last] = pos
		return
	}
	tl.positions = append(tl.positions, pos)
}

// replaces reports whether pos takes the place of the position last before it:
// both are the same place in the text.
func replaces(pos, last CombinedPos) bool {
	return last.Runes == pos.Runes && (last.Y != pos.Y || last.X == pos.X)
}

// linePositions returns the caret positions on screen line i, sorted by rune.
// They are valid until a call for a line far from it.
func (tl *TextLayout) linePositions(i int) []CombinedPos {
	slot := &tl.linePos[i%len(tl.linePos)]
	if slot.number == i+1 {
		return slot.positions
	}
	tl.positions = slot.positions[:0]
	// The end of a wrapped line is the start of the next one.
	var next CombinedPos
	hasNext := i+1 < len(tl.Lines)
	if hasNext {
		first := tl.Lines[i+1]
		first.Glyphs = first.Glyphs[:min(1, len(first.Glyphs))]
		tl.indexGlyphs(i+1, first)
		if hasNext = len(tl.positions) > 0; hasNext {
			next = tl.positions[0]
		}
	}
	tl.positions = tl.positions[:0]
	tl.indexGlyphs(i, tl.Lines[i])
	if last := len(tl.positions) - 1; hasNext && last >= 0 && replaces(next, tl.positions[last]) {
		tl.positions = tl.positions[:last]
	}
	slot.number, slot.positions = i+1, tl.positions
	return tl.positions
}

// posIndex is where a caret position is: number i on a screen line.
type posIndex struct {
	line, i int
}

// after returns the first position after at.
func (tl *TextLayout) after(at posIndex) (CombinedPos, posIndex, bool) {
	at.i++
	for ; at.line < len(tl.Lines); at = (posIndex{line: at.line + 1}) {
		if ps := tl.linePositions(at.line); at.i < len(ps) {
			return ps[at.i], at, true
		}
	}
	return CombinedPos{}, posIndex{}, false
}

// lastBefore returns the last position above screen line.
func (tl *TextLayout) lastBefore(line int) (CombinedPos, posIndex, bool) {
	for line--; line >= 0; line-- {
		if ps := tl.linePositions(line); len(ps) > 0 {
			return ps[len(ps)-1], posIndex{line, len(ps) - 1}, true
		}
	}
	return CombinedPos{}, posIndex{}, false
}

// Glyph indexes the provided glyph, generating text cursor positions for it.
func (tl *TextLayout) indexGlyphs(idx int, line Line) {
	pos := CombinedPos{}
	pos.Runes = line.RuneOff
	pos.LineCol.Line = idx

	midCluster := false
	clusterAdvance := fixed.I(0)
	var direction text.Flags

	for _, gl := range line.Glyphs {
		// needsNewLine := gl.Flags&text.FlagLineBreak != 0
		needsNewRun := gl.Flags&text.FlagRunBreak != 0
		breaksParagraph := gl.Flags&text.FlagParagraphBreak != 0
		breaksCluster := gl.Flags&text.FlagClusterBreak != 0
		// We should insert new positions if the glyph we're processing terminates
		// a glyph cluster, has nonzero runes, and is not a hard newline.
		insertPositionsWithin := breaksCluster && !breaksParagraph && gl.Runes > 0

		// Get the text direction.
		direction = gl.Flags & text.FlagTowardOrigin
		pos.TowardOrigin = direction == text.FlagTowardOrigin
		if !midCluster {
			// Create the text position prior to the glyph.
			pos.X = gl.X
			pos.Y = int(gl.Y)
			pos.Ascent = gl.Ascent
			pos.Descent = gl.Descent
			if pos.TowardOrigin {
				pos.X += gl.Advance
			}
			tl.insertPosition(pos)
		}

		midCluster = !breaksCluster
		if breaksParagraph {
			// Paragraph breaking clusters shouldn't have positions generated for both
			// sides of them. They're always zero-width, so doing so would
			// create two visually identical cursor positions. Just reset
			// cluster state, increment by their runes, and move on to the
			// next glyph.
			clusterAdvance = 0
			pos.Runes += int(gl.Runes)
		}

		// Always track the cumulative advance added by the glyph, even if it
		// doesn't terminate a cluster itself.
		clusterAdvance += gl.Advance
		if insertPositionsWithin {
			// Construct the text positions _within_ gl.
			pos.Y = int(gl.Y)
			pos.Ascent = gl.Ascent
			pos.Descent = gl.Descent
			width := clusterAdvance
			positionCount := int(gl.Runes)
			runesPerPosition := 1
			if gl.Flags&text.FlagTruncator != 0 {
				// Treat the truncator as a single unit that is either selected or not.
				positionCount = 1
				runesPerPosition = int(gl.Runes)
			}
			perRune := width / fixed.Int26_6(positionCount)
			adjust := fixed.Int26_6(0)
			if pos.TowardOrigin {
				// If RTL, subtract increments from the width of the cluster
				// instead of adding.
				adjust = width
				perRune = -perRune
			}
			for i := 1; i <= positionCount; i++ {
				pos.X = gl.X + adjust + perRune*fixed.Int26_6(i)
				pos.Runes += runesPerPosition
				pos.LineCol.Col += runesPerPosition
				tl.insertPosition(pos)
			}
			clusterAdvance = 0
		}

		if needsNewRun {
			pos.RunIndex++
		}
	}

}

// This method and some of the following methods are adapted from the Gio's package gioui.org/widget.
// Original copyright (c) 2018-2025 Elias Naur and Gio contributors.
//
// incrementPosition returns the next position after pos (if any). Pos _must_ be
// an unmodified position acquired from one of the closest* methods. If eof is
// true, there was no next position.
func (tl *TextLayout) incrementPosition(pos CombinedPos) (next CombinedPos, eof bool) {
	candidate, at := tl.closestToRune(pos.Runes)
	for {
		following, followingAt, ok := tl.after(at)
		if !ok {
			return candidate, true
		}
		if candidate == pos {
			return following, false
		}
		candidate, at = following, followingAt
	}
}

// ClosestToRune returns the first position at runeIdx, or the last one before it.
func (tl *TextLayout) ClosestToRune(runeIdx int) CombinedPos {
	pos, _ := tl.closestToRune(runeIdx)
	return pos
}

func (tl *TextLayout) closestToRune(runeIdx int) (CombinedPos, posIndex) {
	line := sort.Search(len(tl.Lines), func(i int) bool {
		return tl.Lines[i].RuneOff+tl.Lines[i].Runes >= runeIdx
	})
	// The rune is usually on this line. If not, its positions start after the rune.
	at := posIndex{line: line, i: -1}
	pos, first, ok := tl.after(at)
	if !ok || pos.Runes > runeIdx {
		if pos, at, ok = tl.lastBefore(line); !ok {
			at = posIndex{line: 0, i: -1}
		}
	} else if at = first; pos.Runes == runeIdx {
		return pos, at
	} else {
		ps := tl.linePositions(at.line)
		at.i = sort.Search(len(ps), func(i int) bool { return ps[i].Runes >= runeIdx })
		if at.i < len(ps) && ps[at.i].Runes == runeIdx {
			return ps[at.i], at
		}
		at.i--
		pos = ps[at.i]
	}
	for {
		next, nextAt, more := tl.after(at)
		if !more || ok && next.Runes > runeIdx {
			return pos, at
		}
		pos, at, ok = next, nextAt, true
		if pos.Runes >= runeIdx {
			return pos, at
		}
	}
}

func (tl *TextLayout) ClosestToLineCol(lineCol ScreenPos) CombinedPos {
	if lineCol.Line >= 0 && lineCol.Line < len(tl.Lines) {
		ps := tl.linePositions(lineCol.Line)
		i := sort.Search(len(ps), func(i int) bool { return ps[i].LineCol.Col >= lineCol.Col })
		if i < len(ps) && ps[i].LineCol == lineCol {
			return ps[i]
		}
		if i > 0 {
			return ps[i-1]
		}
	}
	if pos, _, ok := tl.lastBefore(min(max(lineCol.Line, 0), len(tl.Lines))); ok {
		return pos
	}
	pos, _, _ := tl.after(posIndex{line: 0, i: -1})
	return pos
}

func (tl *TextLayout) ClosestToXY(x fixed.Int26_6, y int) CombinedPos {
	if len(tl.Lines) == 0 {
		return CombinedPos{}
	}
	line := sort.Search(len(tl.Lines), func(i int) bool {
		return tl.Lines[i].YOff+tl.Lines[i].Descent.Round() >= y
	})
	// If no line is below the provided Y, the text is too short: take its end.
	if line == len(tl.Lines) {
		last, _, _ := tl.lastBefore(line)
		if tl.LineHidden(last.LineCol.Line) {
			return tl.ClosestToLineCol(ScreenPos{Line: tl.VisibleLine(last.LineCol.Line, -1), Col: math.MaxInt})
		}
		return last
	}
	if tl.LineHidden(line) {
		// A folded line shares its Y with the header above it.
		line = tl.VisibleLine(line, -1)
	}
	first, at, ok := tl.after(posIndex{line: line, i: -1})
	if !ok {
		last, _, _ := tl.lastBefore(line)
		return last
	}
	// Find the best X coordinate.
	closest := first
	closestDist := dist(first.X, x)
	// NOTE(whereswaldon): there isn't a simple way to accelerate this. Bidi text means that the x coordinates
	// for positions have no fixed relationship. In the future, we can consider sorting the positions
	// on a line by their x coordinate and caching that. It'll be a one-time O(nlogn) per line, but
	// subsequent uses of this function for that line become O(logn). Right now it's always O(n).
	for _, candidate := range tl.linePositions(at.line)[at.i+1:] {
		distance := dist(candidate.X, x)
		// If we are *really* close to the current position candidate, just choose it.
		if distance.Round() == 0 {
			return candidate
		}
		if distance < closestDist {
			closestDist = distance
			closest = candidate
		}
	}
	return closest
}

// locate returns highlight regions covering the glyphs that represent the runes in
// [startRune,endRune). If the rects parameter is non-nil, locate will use it to
// return results instead of allocating, provided that there is enough capacity.
// The returned regions have their Bounds specified relative to the provided
// viewport.
func (tl *TextLayout) Locate(viewport image.Rectangle, startRune, endRune int, rects []Region) []Region {
	if startRune > endRune {
		startRune, endRune = endRune, startRune
	}
	rects = rects[:0]
	caretStart := tl.ClosestToRune(startRune)
	caretEnd := tl.ClosestToRune(endRune)

	for lineIdx := caretStart.LineCol.Line; lineIdx < len(tl.Lines); lineIdx++ {
		if lineIdx > caretEnd.LineCol.Line {
			break
		}
		if tl.LineHidden(lineIdx) {
			continue
		}
		pos := tl.ClosestToLineCol(ScreenPos{Line: lineIdx})
		if int(pos.Y)+pos.Descent.Ceil() < viewport.Min.Y {
			continue
		}
		if int(pos.Y)-pos.Ascent.Ceil() > viewport.Max.Y {
			break
		}
		line := tl.Lines[lineIdx]
		if lineIdx > caretStart.LineCol.Line && lineIdx < caretEnd.LineCol.Line {
			startX := line.XOff
			endX := startX + line.Width
			// The entire line is selected.
			rects = append(rects, makeRegion(line, pos.Y, startX, endX))
			continue
		}
		selectionStart := caretStart
		selectionEnd := caretEnd
		if lineIdx != caretStart.LineCol.Line {
			// This line does not contain the beginning of the selection.
			selectionStart = tl.ClosestToLineCol(ScreenPos{Line: lineIdx})
		}
		if lineIdx != caretEnd.LineCol.Line {
			// This line does not contain the end of the selection.
			selectionEnd = tl.ClosestToLineCol(ScreenPos{Line: lineIdx, Col: math.MaxInt})
		}

		var (
			startX, endX fixed.Int26_6
			eof          bool
		)
	lineLoop:
		for !eof {
			startX = selectionStart.X
			if selectionStart.RunIndex == selectionEnd.RunIndex {
				// Commit selection.
				endX = selectionEnd.X
				rects = append(rects, makeRegion(line, pos.Y, startX, endX))
				break
			} else {
				currentDirection := selectionStart.TowardOrigin
				previous := selectionStart
			runLoop:
				for !eof {
					// Increment the start position until the next logical run.
					for startRun := selectionStart.RunIndex; selectionStart.RunIndex == startRun; {
						previous = selectionStart
						selectionStart, eof = tl.incrementPosition(selectionStart)
						if eof {
							endX = selectionStart.X
							rects = append(rects, makeRegion(line, pos.Y, startX, endX))
							break runLoop
						}
					}
					if selectionStart.TowardOrigin != currentDirection {
						endX = previous.X
						rects = append(rects, makeRegion(line, pos.Y, startX, endX))
						break
					}
					if selectionStart.RunIndex == selectionEnd.RunIndex {
						// Commit selection.
						endX = selectionEnd.X
						rects = append(rects, makeRegion(line, pos.Y, startX, endX))
						break lineLoop
					}
				}
			}
		}
	}
	for i := range rects {
		rects[i].Bounds = rects[i].Bounds.Sub(viewport.Min)
	}
	return rects
}

func dist(a, b fixed.Int26_6) fixed.Int26_6 {
	if a > b {
		return a - b
	}
	return b - a
}

func absFixed(i fixed.Int26_6) fixed.Int26_6 {
	if i < 0 {
		return -i
	}
	return i
}

func fixedToFloat(i fixed.Int26_6) float32 {
	return float32(i) / 64.0
}

func floatToFixed(f float32) fixed.Int26_6 {
	return fixed.Int26_6(f * 64)
}
