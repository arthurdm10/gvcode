package gvcode

import (
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
)

// lineRecorder is a gutter column that records how many lines each frame gives it.
type lineRecorder struct{ lines []int }

func (r *lineRecorder) ID() string    { return "recorder" }
func (r *lineRecorder) Priority() int { return 0 }
func (r *lineRecorder) Width(layout.Context, *text.Shaper, text.Parameters, int) unit.Dp {
	return 10
}
func (r *lineRecorder) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	r.lines = append(r.lines, len(ctx.Paragraphs))
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func TestGutterShowsTheTextOfTheSameFrame(t *testing.T) {
	rec := &lineRecorder{}
	e := &Editor{}
	e.WithOptions(WithGutter(rec))
	e.SetText("one\ntwo\nthree")
	frame := focusedFrames(e)
	if rec.lines[0] != 3 {
		t.Errorf("the gutter of the first frame has %d lines, want 3", rec.lines[0])
	}
	e.SetText("one\ntwo")
	frame(time.Unix(100, 0))
	if got := rec.lines[len(rec.lines)-1]; got != 2 {
		t.Errorf("the gutter of a new text has %d lines, want 2", got)
	}
}
