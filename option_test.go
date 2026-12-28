package gvcode

import (
	"image"
	stdColor "image/color"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// focusedFrames focuses e and returns a function that lays it out at a time
// and returns when it asks for the next frame, if it does.
func focusedFrames(e *Editor) func(now time.Time, events ...key.Event) (time.Time, bool) {
	scheme := syntax.ColorScheme{}
	scheme.Foreground = color.MakeColor(stdColor.NRGBA{A: 0xff})
	scheme.SelectColor = color.MakeColor(stdColor.NRGBA{B: 0xff, A: 0x60})
	e.WithOptions(WithTextSize(unit.Sp(14)), WithColorScheme(scheme))
	router, shaper, ops := new(input.Router), text.NewShaper(), new(op.Ops)
	frame := func(now time.Time, events ...key.Event) (time.Time, bool) {
		for _, ev := range events {
			router.Queue(ev)
		}
		ops.Reset()
		e.Layout(layout.Context{Ops: ops, Now: now, Source: router.Source(), Constraints: layout.Exact(image.Pt(400, 300))}, shaper)
		router.Frame(ops)
		return router.WakeupTime()
	}
	start := time.Unix(100, 0)
	frame(start)
	router.Source().Execute(key.FocusCmd{Tag: e})
	frame(start)
	frame(start)
	return frame
}

func TestWithCaretBlink(t *testing.T) {
	for _, blink := range []bool{true, false} {
		e := &Editor{}
		e.SetText("abc")
		e.WithOptions(WithCaretBlink(blink))
		frame := focusedFrames(e)
		hidden := time.Unix(100, 0).Add(700 * time.Millisecond) // a blinking caret is hidden then
		_, asked := frame(hidden)
		if e.showCaret == blink {
			t.Errorf("blink %v: caret shown = %v", blink, e.showCaret)
		}
		if asked != blink {
			t.Errorf("blink %v: asked for a frame = %v", blink, asked)
		}
	}
}

func TestWithOccurrenceHighlights(t *testing.T) {
	marked := func(e *Editor) bool {
		tree := reflect.ValueOf(e.text).Elem().FieldByName("decorations")
		return len((*decoration.DecorationTree)(tree.UnsafePointer()).QueryRange(0, e.Len())) > 0
	}
	right := key.Event{Name: key.NameRightArrow, State: key.Press}
	extend := key.Event{Name: key.NameRightArrow, Modifiers: key.ModShift, State: key.Press}
	for _, enabled := range []bool{true, false} {
		for _, ev := range []key.Event{right, extend} {
			e := &Editor{}
			e.SetText(strings.Repeat("abc ", 3))
			e.WithOptions(WithOccurrenceHighlights(enabled))
			focusedFrames(e)(time.Unix(100, 0), ev)
			if got := marked(e); got != enabled {
				t.Errorf("enabled %v, modifiers %q: highlighted = %v", enabled, ev.Modifiers, got)
			}
			e.WithOptions(WithOccurrenceHighlights(false))
			if marked(e) {
				t.Errorf("highlights remain after turning them off")
			}
		}
	}
}

// Decorations are only looked at again after an edit, which must move them.
func TestDecorationsFollowEdits(t *testing.T) {
	e := &Editor{}
	e.SetText("abc def")
	frame := focusedFrames(e)
	e.AddDecorations(decoration.Decoration{Source: "test", Start: 4, End: 7})
	frame(time.Unix(100, 0))
	start := func() int {
		tree := reflect.ValueOf(e.text).Elem().FieldByName("decorations")
		all := (*decoration.DecorationTree)(tree.UnsafePointer()).QueryRange(0, e.Len())
		if len(all) != 1 {
			t.Fatalf("%d decorations, want 1", len(all))
		}
		return all[0].Start
	}

	e.SetCaret(0, 0)
	e.Insert("xy")
	frame(time.Unix(100, 0))
	if got := start(); got != 6 {
		t.Fatalf("after an insertion the decoration starts at %d, want 6", got)
	}
}
